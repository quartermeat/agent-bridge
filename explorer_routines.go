package main

// Deterministic play routines, taken from what worked for the LLM Captain
// (CAPTAIN-NOTES.md): eat, harvest_nearest_ore and gather_plant.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	explorerVitalLow     = 0.3
	explorerThirsty      = 0.6
	explorerKeyHoldMS    = 150
	explorerEatSettle    = 2 * time.Second
	explorerOreReachM    = 25.0 // "ore it passes"
	explorerBurstMS      = 3000
	explorerBurstsPerRun = 2 // the Harvester overheats after about 6-9 s
	explorerVent         = 5 * time.Second
)

// Whole words only: "Build Base Core" and "explore" must not count as ore.
var explorerOreWords = regexp.MustCompile(`(?i)\b(ores?|titanium|wolfram|calcium|meteorite)\b`)

type explorerQuests struct {
	needsOre bool
	progress float64 // sum of all task counters
}

func explorerParseQuests(result map[string]json.RawMessage) (explorerQuests, error) {
	var q explorerQuests
	var objectives []struct {
		Title string `json:"title"`
		State string `json:"state"`
		Done  bool   `json:"done"`
		Tasks []struct {
			Title       string  `json:"title"`
			Description string  `json:"description"`
			Current     float64 `json:"current"`
			Done        bool    `json:"done"`
		} `json:"tasks"`
	}
	if json.Unmarshal(result["objectives"], &objectives) != nil {
		return q, errors.New("invalid quests")
	}
	for _, o := range objectives {
		for _, task := range o.Tasks {
			q.progress += task.Current
		}
		if o.Done || o.State != "Active" && !strings.HasSuffix(o.State, "::Active") {
			continue
		}
		open := 0
		for _, task := range o.Tasks {
			if task.Done {
				continue
			}
			open++
			if explorerOreWords.MatchString(task.Title + " " + task.Description) {
				q.needsOre = true
			}
		}
		// The title counts only while some task is still open (or none are listed).
		if (open > 0 || len(o.Tasks) == 0) && explorerOreWords.MatchString(o.Title) {
			q.needsOre = true
		}
	}
	return q, nil
}

func (e *explorer) refreshQuests(ctx context.Context) error {
	result, err := e.tool(ctx, "quests", nil, crewmateToolTimeout)
	if err != nil {
		return err
	}
	q, err := explorerParseQuests(result)
	if err != nil {
		return err
	}
	e.quests = q
	return nil
}

// inventoryCount totals every item stack; item names are not always readable.
func (e *explorer) inventoryCount(ctx context.Context) (float64, error) {
	result, err := e.tool(ctx, "inventory", nil, crewmateToolTimeout)
	if err != nil {
		return 0, err
	}
	var items []struct {
		Count float64 `json:"count"`
	}
	if json.Unmarshal(result["items"], &items) != nil {
		return 0, errors.New("invalid inventory")
	}
	total := 0.0
	for _, item := range items {
		total += item.Count
	}
	return total, nil
}

// explorerVitals returns each readable vital as a fraction of its maximum.
func explorerVitals(state map[string]json.RawMessage) map[string]float64 {
	var attrs map[string]map[string]struct {
		Current *float64 `json:"current"`
	}
	vitals := map[string]float64{}
	if json.Unmarshal(state["attributes"], &attrs) != nil {
		return vitals
	}
	for _, name := range []string{"Health", "Hydration", "Calories"} {
		current, maximum := attrs[name]["Current"+name].Current, attrs[name]["Max"+name].Current
		if current != nil && maximum != nil && *maximum > 0 {
			vitals[name] = *current / *maximum
		}
	}
	return vitals
}

func explorerLowVitals(vitals map[string]float64) []string {
	var low []string
	for name, v := range vitals {
		if v < explorerVitalLow {
			low = append(low, name)
		}
	}
	slices.Sort(low)
	return low
}

func (e *explorer) pressKey(ctx context.Context, key string) error {
	return e.input(ctx, "key", map[string]any{"key": key, "hold_ms": float64(explorerKeyHoldMS)})
}

// survival is the reflex that runs eat when a vital is low.
func (e *explorer) survival(ctx context.Context, state map[string]json.RawMessage) error {
	vitals := explorerVitals(state)
	if v, ok := vitals["Hydration"]; ok {
		e.hydration = v
	} else {
		e.hydration = -1
	}
	if len(explorerLowVitals(vitals)) == 0 {
		e.foodFailed = false
		return nil
	}
	result := e.runRoutine(ctx, "eat", nil, "explorer")
	if !result.OK {
		return errors.New(result.Reason)
	}
	return nil
}

// eat presses the hotbar food key once and re-checks the vitals.
func (e *explorer) eat(ctx context.Context) error {
	e.logf("explorer routine eat")
	if err := e.pressKey(ctx, e.config.FoodKey); err != nil {
		e.actions["food key input failed"]++
		e.noteOnce("food-input", "actions-needed", "Could not send the food key to the game window")
		return err
	}
	if err := e.pause(ctx, explorerEatSettle); err != nil {
		return err
	}
	state, _, err := e.playerState(ctx)
	if err != nil {
		return err
	}
	vitals := explorerVitals(state)
	if v, ok := vitals["Hydration"]; ok {
		e.hydration = v
	}
	low := explorerLowVitals(vitals)
	if len(low) == 0 {
		e.foodFailed = false
		return nil
	}
	e.actions["food did not restore vitals"]++
	if !e.foodFailed { // one note per low-vitals episode
		e.foodFailed = true
		return e.note("actions-needed", fmt.Sprintf("Food key %s did not restore %s above %.0f%%", e.config.FoodKey, strings.Join(low, ", "), explorerVitalLow*100))
	}
	return nil
}

// opportunistic runs the routines that make sense at this stop, with the player
// at p. It reports whether any of them may have moved the player.
func (e *explorer) opportunistic(ctx context.Context, p explorerPoint) bool {
	moved := false
	if e.hydration >= 0 && e.hydration < explorerThirsty {
		if plant, ok := e.nearestTarget(p, explorerIsPlant, 60); ok {
			moved = true
			if result := e.runRoutine(ctx, "gather_plant", map[string]any{"name": plant.Name}, "explorer"); !result.OK && ctx.Err() == nil {
				e.logf("explorer routine gather_plant failed")
				e.actions["gather_plant failed"]++
			}
		}
	}
	if e.config.HarvestSeconds > 0 && e.quests.needsOre && ctx.Err() == nil {
		if moved { // gather_plant walked away from p
			current, err := e.playerLocation(ctx)
			if err != nil {
				return true
			}
			p = current
		}
		if ore, ok := e.nearestTarget(p, explorerIsOre, explorerOreReachM); ok {
			moved = true
			if result := e.runRoutine(ctx, "harvest_nearest_ore", map[string]any{"name": ore.Name}, "explorer"); !result.OK && ctx.Err() == nil {
				e.logf("explorer routine harvest_nearest_ore failed")
				e.actions["harvest_nearest_ore failed"]++
			}
		}
	}
	return moved
}

func explorerIsOre(a explorerActor) bool { return a.Kind == "ore" }

func explorerIsPlant(a explorerActor) bool {
	if a.Kind != "interactable" && a.Kind != "pickup" {
		return false
	}
	s := strings.ToLower(a.Class + " " + a.Name[strings.LastIndexByte(a.Name, '.')+1:])
	return strings.Contains(s, "hydrobulb") || strings.Contains(s, "plant")
}

// nearestTarget finds the untried match closest to p, no farther than reachM.
func (e *explorer) nearestTarget(p explorerPoint, match func(explorerActor) bool, reachM float64) (explorerActor, bool) {
	var best explorerActor
	found := false
	for _, a := range e.nearby {
		if d := explorerDistance(p, a.Loc); d <= reachM && match(a) && !e.tried[a.Name] {
			best, reachM, found = a, d, true
		}
	}
	return best, found
}

// approach walks to a routine target and faces it.
func (e *explorer) approach(ctx context.Context, a explorerActor, stopM float64) error {
	m, err := e.move(ctx, a.Loc, stopM)
	if err != nil {
		return err
	}
	if !m.reached {
		e.actions["routine target unreachable"]++
		return errors.New("target unreachable")
	}
	_, err = e.tool(ctx, "look_at", map[string]any{"x": a.Loc.X, "y": a.Loc.Y, "z": a.Loc.Z}, crewmateToolTimeout)
	return err
}

// gatherPlant (gather_plant) walks to a Hydrobulb-like plant and presses E.
func (e *explorer) gatherPlant(ctx context.Context, plant explorerActor) error {
	e.logf("explorer routine gather_plant")
	e.tried[plant.Name] = true
	if err := e.approach(ctx, plant, 1.5); err != nil {
		return err
	}
	before, beforeErr := e.inventoryCount(ctx)
	if err := e.pressKey(ctx, "e"); err != nil {
		return err
	}
	if err := e.pause(ctx, time.Second); err != nil {
		return err
	}
	after, afterErr := e.inventoryCount(ctx)
	if beforeErr == nil && afterErr == nil && after <= before {
		e.actions["gather_plant gave nothing"]++
		e.noteOnce("gather-empty", "actions-needed", "gather_plant pressed E on "+plant.Class+" but the inventory did not grow")
	}
	return nil
}

// harvestNearestOre (harvest_nearest_ore) walks to the ore, aims, equips the
// Harvester with key 1 and fires in bursts, venting between heat cycles, for at
// most HarvestSeconds. It then checks whether inventory or quests advanced.
func (e *explorer) harvestNearestOre(ctx context.Context, ore explorerActor) error {
	e.logf("explorer routine harvest_nearest_ore")
	e.tried[ore.Name] = true
	if err := e.approach(ctx, ore, 3); err != nil {
		return err
	}
	if err := e.refreshQuests(ctx); err != nil {
		return err
	}
	if !e.quests.needsOre {
		return nil
	}
	questsBefore := e.quests.progress
	itemsBefore, itemsErr := e.inventoryCount(ctx)
	if err := e.pressKey(ctx, "1"); err != nil {
		return err
	}
	if err := e.pause(ctx, time.Second); err != nil {
		return err
	}
	remaining := time.Duration(e.config.HarvestSeconds) * time.Second
	for burst := 1; remaining > 0; burst++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		fire := min(remaining, explorerBurstMS*time.Millisecond)
		if err := e.input(ctx, "click", map[string]any{"button": float64(1), "hold_ms": float64(fire.Milliseconds())}); err != nil {
			return err
		}
		remaining -= fire
		if burst%explorerBurstsPerRun == 0 && remaining > 0 {
			vent := min(remaining, explorerVent)
			if err := e.pause(ctx, vent); err != nil {
				return err
			}
			remaining -= vent
		}
	}
	itemsAfter, afterErr := e.inventoryCount(ctx)
	if err := e.refreshQuests(ctx); err != nil {
		return err
	}
	gained := e.quests.progress > questsBefore || itemsErr == nil && afterErr == nil && itemsAfter > itemsBefore
	if !gained {
		if itemsErr != nil || afterErr != nil {
			return errors.New("harvest result unverified")
		}
		e.actions["harvest_nearest_ore gave nothing"]++
		e.noteOnce("harvest-empty", "actions-needed", "harvest_nearest_ore fired at "+ore.Class+" but neither inventory nor quests advanced")
		return nil
	}
	items := "unknown"
	if itemsErr == nil && afterErr == nil {
		items = fmt.Sprintf("%+.0f", itemsAfter-itemsBefore)
	}
	return e.note("progress", fmt.Sprintf("explorer harvested %s near cell %s (inventory %s, quest progress %+.0f)", ore.Class, e.grid.closest(ore.Loc), items, e.quests.progress-questsBefore))
}
