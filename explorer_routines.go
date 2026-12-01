package main

// Deterministic play routines, taken from what worked for the LLM Captain
// (CAPTAIN-NOTES.md): eat, harvest_nearest_ore and gather_plant.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	explorerVitalLow      = 0.3
	explorerThirsty       = 0.6
	explorerKeyHoldMS     = 150
	explorerEatSettle     = 2 * time.Second
	explorerOreReachM     = 25.0 // "ore it passes"
	explorerBurstMS       = 3000
	explorerBurstsPerRun  = 2 // the Harvester overheats after about 6-9 s
	explorerVent          = 5 * time.Second
	explorerParched       = 0.4 // below this, walk to a known Hydrobulb
	explorerPlantReachM   = 60.0
	explorerEatLimit      = 2
	explorerEatBackoff    = 5 * time.Minute
	explorerWalkLegs      = 12
	explorerNoFood        = "no food in inventory"
	explorerFoodKeyFailed = "food key did not restore vitals"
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
	if inputLocked() {
		return errInputLocked
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.config.OSInput {
		hold := explorerKeyHoldMS
		if e.config.InputDisplay != "" {
			hold = e.config.KeyHoldMS
			if hold == 0 {
				hold = 700
			}
		}
		return e.input(ctx, "key", map[string]any{"key": key, "hold_ms": float64(hold)})
	}
	var name string
	var args map[string]any
	switch key {
	case "e":
		name, args = "input_action", map[string]any{"action": "Interact", "hold_ms": explorerKeyHoldMS}
	case "f":
		name = "ui_take_all"
	case "q":
		name = "ui_close"
	case "1":
		name, args = "hotbar_use", map[string]any{"index": 0}
	default:
		if index, ok := explorerFoodIndex(key); ok {
			name, args = "hotbar_use", map[string]any{"index": index}
		} else {
			return fmt.Errorf("in-game input unavailable: key %s", key)
		}
	}
	_, err := e.tool(ctx, name, args, crewmateToolTimeout)
	if key == "1" && explorerToolDisabled(err) {
		name = "input_action"
		_, err = e.tool(ctx, name, map[string]any{"action": "EquipNextWeapon", "hold_ms": explorerKeyHoldMS}, crewmateToolTimeout)
	}
	if explorerToolDisabled(err) {
		return fmt.Errorf("in-game input unavailable: %s", name)
	}
	return err
}

func (e *explorer) fireInput(ctx context.Context, hold time.Duration) error {
	if inputLocked() {
		return errInputLocked
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.config.OSInput {
		return e.input(ctx, "click", map[string]any{"button": float64(1), "hold_ms": float64(hold.Milliseconds())})
	}
	_, err := e.tool(ctx, "input_action", map[string]any{"action": "WeaponPrimaryFire", "hold_ms": hold.Milliseconds()}, hold+crewmateToolTimeout)
	if explorerToolDisabled(err) {
		return errors.New("in-game input unavailable: input_action")
	}
	return err
}

// survival is the reflex that runs eat when a vital is low.
func (e *explorer) survival(ctx context.Context, state map[string]json.RawMessage) error {
	vitals := explorerVitals(state)
	if v, ok := vitals["Hydration"]; ok {
		e.hydration = v
	} else {
		e.hydration = -1
	}
	e.vitalsLow = len(explorerLowVitals(vitals)) > 0
	if !e.vitalsLow {
		e.foodFailed, e.eatFails, e.eatBackoffUntil = false, 0, time.Time{}
		return nil
	}
	if e.now().Before(e.eatBackoffUntil) {
		return nil
	}
	result := e.runRoutine(ctx, "eat", nil, "explorer")
	if result.Reason == explorerNoFood {
		if p, err := e.playerLocation(ctx); err == nil && e.nearLander(ctx, p) {
			result = e.runRoutine(ctx, "get_food", nil, "explorer")
		}
		if result.Reason == explorerNoFood {
			e.noteOnce("no-food", "actions-needed", "no food; need foraging")
		}
	}
	if result.OK {
		e.eatFails = 0
		return nil
	}
	if !inputLocked() && result.Reason != errExplorerDead.Error() && ctx.Err() == nil {
		// After the limit, each further failure starts a new backoff.
		if e.eatFails++; e.eatFails >= explorerEatLimit {
			e.eatBackoffUntil = e.now().Add(explorerEatBackoff)
		}
	}
	return errors.New(result.Reason)
}

// eat assigns a known consumable and uses it through the mod. Older mods fall
// back to the configured key only when the new tools are disabled.
func (e *explorer) eat(ctx context.Context) error {
	e.logf("explorer routine eat")
	index, ok := explorerFoodIndex(e.config.FoodKey)
	if ok {
		missing, attempted := 0, 0
		usedAny, disabled := false, false
		candidates := e.config.FoodItems
		if candidates == "" {
			candidates = "Food,Bar,Chew,Fluid,Gel,Polifruit,Hydrobulb"
		}
		for _, item := range strings.Split(candidates, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			attempted++
			assigned, err := e.tool(ctx, "hotbar_assign", map[string]any{"item": item, "index": index}, crewmateToolTimeout)
			if err != nil {
				if strings.Contains(strings.ToLower(err.Error()), "matching consumable not found") {
					missing++
					continue
				}
				if explorerToolDisabled(err) {
					disabled = true
					break
				}
				return err
			}
			if string(assigned["assigned"]) != "true" {
				return errors.New("invalid hotbar_assign result")
			}
			used, err := e.tool(ctx, "hotbar_use", map[string]any{"index": index}, 5*time.Second)
			if err != nil {
				if explorerToolDisabled(err) {
					disabled = true
					break
				}
				return err
			}
			var before, after map[string]float64
			usedAny = true
			_ = json.Unmarshal(used["vitals_before"], &before)
			_ = json.Unmarshal(used["vitals_after"], &after)
			for vital, value := range after {
				if value > before[vital] {
					e.foodFailed = false
					if state, _, err := e.playerState(ctx); err == nil {
						if hydration, ok := explorerVitals(state)["Hydration"]; ok {
							e.hydration = hydration
						}
					}
					return nil
				}
			}
		}
		if !disabled && missing == attempted && attempted > 0 {
			e.foodFailed = true
			return nil
		}
		if !disabled && attempted == 0 {
			return errors.New("no food candidates configured")
		}
		if !disabled && usedAny {
			return errors.New("consumable did not restore vitals")
		}
	}
	if err := e.pressKey(ctx, e.config.FoodKey); err != nil {
		if ctx.Err() != nil {
			return err
		}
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
	e.foodFailed = true
	e.noteOnce("no-food-key", "actions-needed", fmt.Sprintf("Food key %s did not restore %s above %.0f%%", e.config.FoodKey, strings.Join(low, ", "), explorerVitalLow*100))
	return errors.New(explorerFoodKeyFailed)
}

func explorerToolDisabled(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "tool disabled") || strings.Contains(s, "unknown tool") || strings.Contains(s, "not enabled")
}

func explorerFoodIndex(key string) (int, bool) {
	if len(key) != 1 || key[0] < '0' || key[0] > '9' {
		return 0, false
	}
	if key == "0" {
		return 9, true
	}
	return int(key[0] - '1'), true
}

// opportunistic runs the routines that make sense at this stop, with the player
// at p. It reports whether any of them may have moved the player.
func (e *explorer) opportunistic(ctx context.Context, p explorerPoint) bool {
	moved := false
	if e.hydration >= 0 && e.hydration < explorerThirsty {
		if plant, ok := e.thirstTarget(p); ok {
			moved = true
			if result := e.runRoutine(ctx, "gather_plant", map[string]any{"name": plant.Name}, "explorer"); !result.OK && ctx.Err() == nil {
				e.logf("explorer routine gather_plant failed")
				e.actions["gather_plant failed"]++
			}
		}
	}
	questHandled := false
	if ctx.Err() == nil {
		var ran bool
		questHandled, ran = e.questPolicy(ctx)
		moved = moved || ran
	}
	// A quest with a policy chooses its own ore.
	if !questHandled && e.config.HarvestSeconds > 0 && e.quests.needsOre && ctx.Err() == nil {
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

func explorerIsHydrobulb(a explorerActor) bool {
	return explorerIsPlant(a) && strings.Contains(strings.ToLower(a.Class+" "+a.Name), "hydrobulb")
}

// thirstTarget picks a plant to gather. A parched player prefers Hydrobulbs,
// including ones remembered in the map that are out of sight.
func (e *explorer) thirstTarget(p explorerPoint) (explorerActor, bool) {
	if e.hydration < explorerParched {
		if a, ok := e.nearestTarget(p, explorerIsHydrobulb, explorerPlantReachM); ok {
			return a, true
		}
		if a, ok := e.knownHydrobulb(p, ""); ok {
			return a, true
		}
	}
	return e.nearestTarget(p, explorerIsPlant, explorerPlantReachM)
}

// knownHydrobulb finds the closest untried Hydrobulb in map.jsonl that is not
// in a dangerous cell, or the one called name.
func (e *explorer) knownHydrobulb(p explorerPoint, name string) (explorerActor, bool) {
	rows, err := e.mapQuery("", &p, e.grid.RadiusM, 1000)
	if err != nil {
		e.logf("explorer map read failed")
		return explorerActor{}, false
	}
	// Filter after a nearest-first query of the whole map within the radius.
	for _, row := range rows {
		a := explorerActor{}
		a.Name, _ = row["name"].(string)
		a.Class, _ = row["class"].(string)
		a.Kind, _ = row["kind"].(string)
		a.Loc, _ = row["loc"].(explorerPoint)
		if name != "" && a.Name != name || name == "" && e.tried[a.Name] || !explorerIsHydrobulb(a) {
			continue
		}
		if c := e.grid.Cells[e.grid.closest(a.Loc)]; c != nil && c.dangerous() {
			continue
		}
		return a, true
	}
	return explorerActor{}, false
}

// plantTarget resolves gather_plant's target from what is nearby, then the map.
func (e *explorer) plantTarget(p explorerPoint, args map[string]any) (explorerActor, bool) {
	if a, ok := e.routineTarget(p, explorerIsPlant, explorerPlantReachM, args); ok {
		return a, true
	}
	name, _ := args["name"].(string)
	return e.knownHydrobulb(p, name)
}

// walkTo covers distances longer than one move_to: it keeps going while each leg
// gets closer, and tries up to detours sideways steps when one does not.
func (e *explorer) walkTo(ctx context.Context, target explorerPoint, stopM float64, detours int, generation uint64) (bool, error) {
	left, sign := math.Inf(1), 1.0
	for range explorerWalkLegs {
		if e.control.currentGeneration() != generation {
			return false, errExplorerInterrupted
		}
		m, err := e.move(ctx, target, stopM)
		if err != nil || m.reached {
			return m.reached, err
		}
		if !m.located {
			break
		}
		if d := explorerDistance(m.loc, target); left-d >= 3 {
			left = d
			continue
		}
		if detours == 0 {
			break
		}
		detours--
		if _, err := e.move(ctx, explorerDetour(m.loc, target, e.grid.CellM, sign), 2); err != nil {
			return false, err
		}
		sign = -sign
	}
	return false, nil
}

// approach walks to a routine target and faces it.
func (e *explorer) approach(ctx context.Context, a explorerActor, stopM float64) error {
	reached, err := e.walkTo(ctx, a.Loc, stopM, 0, e.control.currentGeneration())
	if err != nil {
		return err
	}
	if !reached {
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

// fireHarvester equips the Harvester with key 1 and fires in bursts, venting
// between heat cycles, for at most HarvestSeconds. A non-nil done is asked after
// each burst; fireHarvester stops, and reports true, when it says so.
func (e *explorer) fireHarvester(ctx context.Context, done func() (bool, error)) (bool, error) {
	if err := e.pressKey(ctx, "1"); err != nil {
		return false, err
	}
	if err := e.pause(ctx, time.Second); err != nil {
		return false, err
	}
	remaining := time.Duration(e.config.HarvestSeconds) * time.Second
	for burst := 1; remaining > 0; burst++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		fire := min(remaining, explorerBurstMS*time.Millisecond)
		if inputLocked() {
			return false, errInputLocked
		}
		if err := e.fireInput(ctx, fire); err != nil {
			return false, err
		}
		remaining -= fire
		if done != nil {
			if ok, err := done(); ok || err != nil {
				return ok, err
			}
		}
		if burst%explorerBurstsPerRun == 0 && remaining > 0 {
			vent := min(remaining, explorerVent)
			if err := e.pause(ctx, vent); err != nil {
				return false, err
			}
			remaining -= vent
		}
	}
	return false, nil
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
	if _, err := e.fireHarvester(ctx, nil); err != nil {
		return err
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
