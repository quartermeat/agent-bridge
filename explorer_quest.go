package main

// Quest-driven policy: the HUD objective picks which routines run, and
// mine_target works an ore for the Meteorite Heart quest.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	explorerMineSearchM  = 400.0
	explorerMineStopM    = 3.0
	explorerMineCloseM   = 5.0 // a large ore can keep the player this far out
	explorerMineOres     = 3   // ores per run, and per quest title for the policy
	explorerMineDetours  = 3
	explorerQuestRetry   = 2 * time.Minute
	explorerMineNoOre    = "no preferred ore found nearby"
	explorerMineNoResult = "mined ores without completing the objective"
)

// explorerObjective is the quest shown on the HUD. The game lists no done flags.
type explorerObjective struct {
	Title string         `json:"title"`
	Tasks []explorerTask `json:"tasks"`
}

type explorerTask struct {
	Text   string `json:"text"`
	Cur    int    `json:"cur"`
	Target int    `json:"target"`
	Done   bool   `json:"done"`
}

var explorerCounter = regexp.MustCompile(`\[(\d+)/(\d+)\]`)
var explorerMarkup = regexp.MustCompile(`<[^>]*>`)

type explorerQuestStep struct {
	routine string
	args    map[string]any
}

// explorerQuestPolicies maps a part of an objective title to a routine chain.
var explorerQuestPolicies = map[string][]explorerQuestStep{
	"Meteorite Heart": {{"mine_target", map[string]any{"filter": "MeteOre", "prefer": []string{"TipMeteOre", "MediumMeteOre"}}}},
	"Base Core":       {{"place_base_core", nil}},
	// TODO: "Basic Building Materials": mine Titanium and Wolfram, then print 120 at the lander's Basic Item Printer.
	// TODO: "Titanium": mine Titanium ore.
	// TODO: "Wolfram": mine Wolfram ore.
	// TODO: "print": print components at the lander printer.
}

func explorerQuestPolicy(title string) ([]explorerQuestStep, bool) {
	lower := strings.ToLower(title)
	for _, key := range slices.Sorted(maps.Keys(explorerQuestPolicies)) {
		if strings.Contains(lower, strings.ToLower(key)) {
			return explorerQuestPolicies[key], true
		}
	}
	return nil, false
}

// explorerList decodes a list; the mod may encode an empty one as {}.
func explorerList(raw json.RawMessage, v any) error {
	if strings.TrimSpace(string(raw)) == "{}" {
		return nil
	}
	return json.Unmarshal(raw, v)
}

// explorerParseObjective returns the first titled objective, or nil for none.
func explorerParseObjective(result map[string]json.RawMessage) (*explorerObjective, error) {
	var rows []struct {
		Title string          `json:"title"`
		Tasks json.RawMessage `json:"tasks"`
	}
	if explorerList(result["objectives"], &rows) != nil {
		return nil, errors.New("invalid objectives")
	}
	for _, row := range rows {
		title := strings.Join(strings.Fields(row.Title), " ")
		if title == "" {
			continue
		}
		var tasks []struct {
			Text string `json:"text"`
		}
		if len(row.Tasks) > 0 && explorerList(row.Tasks, &tasks) != nil {
			return nil, errors.New("invalid objective tasks")
		}
		o := &explorerObjective{Title: title, Tasks: []explorerTask{}}
		for _, t := range tasks {
			clean := strings.Join(strings.Fields(explorerMarkup.ReplaceAllString(t.Text, "")), " ")
			task := explorerTask{Text: clean}
			if match := explorerCounter.FindStringSubmatch(clean); match != nil {
				task.Cur, _ = strconv.Atoi(match[1])
				task.Target, _ = strconv.Atoi(match[2])
				task.Done = task.Target > 0 && task.Cur >= task.Target
			}
			o.Tasks = append(o.Tasks, task)
		}
		return o, nil
	}
	return nil, nil
}

// refreshObjective reads the HUD quest and notes a new title. On an error the
// current objective is cleared, so that the explorer falls back to its other
// behaviour. The last title is kept across gaps to detect a change.
func (e *explorer) refreshObjective(ctx context.Context) error {
	result, err := e.tool(ctx, "objectives", nil, crewmateToolTimeout)
	var o *explorerObjective
	if err == nil {
		o, err = explorerParseObjective(result)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	e.objective = o
	e.publish()
	if o == nil || o.Title == e.questTitle {
		return err
	}
	if e.questTitle != "" {
		if noteErr := e.note("progress", fmt.Sprintf("quest changed: %s -> %s", e.questTitle, o.Title)); noteErr != nil {
			e.logf("explorer note write failed")
		}
	}
	e.questTitle = o.Title
	return nil
}

// questPolicy runs the current objective's routine chain. handled reports that a
// policy owns this quest, and ran that a routine may have moved the player.
func (e *explorer) questPolicy(ctx context.Context) (handled, ran bool) {
	if e.objective == nil {
		return false, false
	}
	title := e.objective.Title
	if strings.Contains(strings.ToLower(title), "basic building materials") {
		if e.vitalsLow || e.noted["printer-ui-recipe"] {
			return true, false
		}
		result := e.runRoutine(ctx, "materials_quest", nil, "explorer")
		if !result.OK && ctx.Err() == nil && !inputLocked() && !e.died {
			e.questRetryAt[title] = e.now().Add(explorerQuestRetry)
		}
		return true, true
	}
	steps, ok := explorerQuestPolicy(title)
	if !ok {
		e.noteOnce("quest-policy-"+title, "actions-needed", fmt.Sprintf("no policy for quest '%s'", title))
		return false, false
	}
	if e.vitalsLow || e.now().Before(e.questRetryAt[title]) {
		return true, false
	}
	if steps[0].routine == "mine_target" && (e.config.HarvestSeconds <= 0 || e.oresMined[title] >= explorerMineOres) {
		return true, false
	}
	for _, step := range steps {
		if ctx.Err() != nil || inputLocked() || e.died {
			break
		}
		args := maps.Clone(step.args)
		if step.routine == "mine_target" {
			args["max"] = explorerMineOres - e.oresMined[title]
		}
		result := e.runRoutine(ctx, step.routine, args, "explorer")
		ran = true
		if !result.OK {
			if ctx.Err() == nil && !inputLocked() && !e.died {
				e.questRetryAt[title] = e.now().Add(explorerQuestRetry)
				e.actions[step.routine+" failed"]++
			}
			break
		}
		if e.objective == nil || e.objective.Title != title {
			break
		}
		if step.routine == "mine_target" && e.oresMined[title] >= explorerMineOres {
			e.noteOnce("quest-exhausted-"+title, "actions-needed", fmt.Sprintf("mined %d ores but quest '%s' did not change", e.oresMined[title], title))
		}
	}
	return true, ran
}

func explorerStrings(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		var out []string
		for _, item := range list {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func explorerMatches(a explorerActor, part string) bool {
	return strings.Contains(strings.ToLower(a.Class+" "+a.Name), strings.ToLower(part))
}

// mineActors lists the loaded actors matching filter.
func (e *explorer) mineActors(ctx context.Context, filter string) ([]explorerActor, error) {
	result, err := e.tool(ctx, "nearby", map[string]any{"radius_m": explorerMineSearchM, "limit": 200, "filter": filter}, crewmateToolTimeout)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(result["actors"])) == "{}" {
		return nil, nil
	}
	return explorerActors(result)
}

// pickOre chooses the nearest untried ore of the earliest preference that has
// one. Without preferences any match will do.
func (e *explorer) pickOre(p explorerPoint, actors []explorerActor, filter string, prefer []string) (explorerActor, bool) {
	if len(prefer) == 0 {
		prefer = []string{filter}
	}
	for _, want := range prefer {
		var best explorerActor
		found, reach := false, explorerMineSearchM
		for _, a := range actors {
			if d := explorerDistance(p, a.Loc); d <= reach && !e.tried[a.Name] && explorerMatches(a, filter) && explorerMatches(a, want) {
				best, reach, found = a, d, true
			}
		}
		if found {
			return best, true
		}
	}
	return explorerActor{}, false
}

// approachOre walks to within a few metres of the ore and aims at it.
func (e *explorer) approachOre(ctx context.Context, ore explorerActor) (bool, error) {
	generation := e.control.currentGeneration()
	for _, detours := range []int{0, explorerMineDetours} {
		reached, err := e.walkTo(ctx, ore.Loc, explorerMineStopM, detours, generation)
		if err != nil {
			return false, err
		}
		if !reached {
			p, err := e.playerLocation(ctx)
			if err != nil {
				return false, err
			}
			reached = explorerDistance(p, ore.Loc) <= explorerMineCloseM
		}
		if reached {
			z := ore.Loc.Z
			if e.config.InputDisplay != "" {
				z += 1.3
			}
			_, err := e.tool(ctx, "look_at", map[string]any{"x": ore.Loc.X, "y": ore.Loc.Y, "z": z}, crewmateToolTimeout)
			return err == nil, err
		}
	}
	return false, nil
}

// mineTarget (mine_target) mines preferred ores one at a time until the
// objective title changes or an ore disappears. It does not read the quests tool.
func (e *explorer) mineTarget(ctx context.Context, args map[string]any) RoutineResult {
	if e.config.HarvestSeconds <= 0 {
		return RoutineResult{Reason: "harvest disabled"}
	}
	filter, _ := args["filter"].(string)
	if filter == "" {
		filter = "MeteOre"
	}
	prefer := explorerStrings(args["prefer"])
	limit := explorerMineOres
	if n, ok := args["max"].(int); ok && n > 0 && n < limit {
		limit = n
	}
	// Without a readable HUD only the ore disappearing can show success.
	if err := e.refreshObjective(ctx); err != nil && ctx.Err() == nil {
		e.logf("explorer objectives unavailable")
	}
	title := ""
	if e.objective != nil {
		title = e.objective.Title
	}
	changed := func() bool { return title != "" && e.objective != nil && e.objective.Title != title }

	unreachable := 0
	for tried := 0; tried < limit; tried++ {
		p, err := e.playerLocation(ctx)
		if err != nil {
			return routineError(err)
		}
		actors, err := e.mineActors(ctx, filter)
		if err != nil {
			return routineError(err)
		}
		ore, ok := e.pickOre(p, actors, filter, prefer)
		if !ok {
			return RoutineResult{Reason: explorerMineNoOre, Evidence: map[string]any{"tried": tried, "unreachable": unreachable}}
		}
		e.logf("explorer routine mine_target")
		reached, err := e.approachOre(ctx, ore)
		if err != nil {
			return routineError(err)
		}
		if !reached {
			e.tried[ore.Name] = true
			e.oresMined[title]++
			e.actions["routine target unreachable"]++
			unreachable++
			continue
		}
		gone := false
		done := func() (bool, error) {
			if err := e.refreshObjective(ctx); ctx.Err() != nil {
				return false, err
			}
			if changed() {
				return true, nil
			}
			// A failed lookup says nothing about the ore.
			if now, err := e.mineActors(ctx, filter); err == nil {
				gone = !slices.ContainsFunc(now, func(a explorerActor) bool { return a.Name == ore.Name })
			}
			return gone, ctx.Err()
		}
		var finished bool
		if e.config.InputDisplay != "" {
			finished, err = e.fireMeteoriteRecipe(ctx, changed)
		} else {
			finished, err = e.fireHarvester(ctx, done)
		}
		if err == nil && !finished && e.config.InputDisplay == "" {
			// The HUD and the world may lag behind the last burst.
			if err = e.pause(ctx, time.Second); err == nil {
				finished, err = done()
			}
		}
		if err != nil {
			return routineError(err) // an interrupted ore may be tried again
		}
		e.tried[ore.Name] = true
		e.oresMined[title]++
		if !finished {
			continue
		}
		reason := "objective changed"
		if gone {
			reason = "ore mined"
		}
		if err := e.note("progress", fmt.Sprintf("explorer mine_target %s near cell %s: %s", ore.Class, e.grid.closest(ore.Loc), reason)); err != nil {
			e.logf("explorer note write failed")
		}
		return RoutineResult{OK: true, Reason: reason, Evidence: map[string]any{"target": ore.Name}}
	}
	return RoutineResult{Reason: explorerMineNoResult, Evidence: map[string]any{"tried": limit, "unreachable": unreachable}}
}

// fireMeteoriteRecipe follows the holds and gaps proven on the private display.
// Only the HUD title confirms that the Heart was collected.
func (e *explorer) fireMeteoriteRecipe(ctx context.Context, changed func() bool) (bool, error) {
	if err := e.pressKey(ctx, "1"); err != nil {
		return false, err
	}
	remaining := time.Duration(e.config.HarvestSeconds) * time.Second
	for burst := 0; burst < 12; burst++ {
		if burst > 0 {
			if remaining <= 1500*time.Millisecond {
				break
			}
			if err := e.pause(ctx, 1500*time.Millisecond); err != nil {
				return false, err
			}
			remaining -= 1500 * time.Millisecond
		}
		fire := min(remaining, 3*time.Second)
		if fire <= 0 {
			break
		}
		if err := e.fireInput(ctx, fire); err != nil {
			return false, err
		}
		remaining -= fire
		if err := e.refreshObjective(ctx); err != nil && ctx.Err() != nil {
			return false, ctx.Err()
		}
		if changed() {
			return true, nil
		}
	}
	return false, nil
}

func (e *explorer) placeBaseCore(ctx context.Context) RoutineResult {
	if e.config.InputDisplay == "" {
		return RoutineResult{Reason: "private input display required"}
	}
	if err := e.refreshObjective(ctx); err != nil {
		return routineError(err)
	}
	if e.objective == nil {
		return RoutineResult{Reason: "objective unavailable"}
	}
	title := e.objective.Title
	if !strings.Contains(strings.ToLower(title), "base core") {
		return RoutineResult{Reason: "Base Core objective not active"}
	}
	if err := e.pressKey(ctx, "b"); err != nil {
		return routineError(err)
	}
	x, y := e.config.BaseCoreX, e.config.BaseCoreY
	if x == 0 && y == 0 {
		x, y = 440, 300
	}
	click := func(hold int) error {
		return e.input(ctx, "click_scaled", map[string]any{"x": float64(x), "y": float64(y), "button": float64(1), "hold_ms": float64(hold)})
	}
	hold := e.config.ClickHoldMS
	if hold == 0 {
		hold = 500
	}
	if err := click(hold); err != nil {
		return routineError(err)
	}
	if err := e.input(ctx, "move_scaled", map[string]any{"x": float64(960), "y": float64(540)}); err != nil {
		return routineError(err)
	}
	place := e.config.PlaceHoldMS
	if place == 0 {
		place = 1200
	}
	if err := e.fireInput(ctx, time.Duration(place)*time.Millisecond); err != nil {
		return routineError(err)
	}
	if err := e.pressKey(ctx, "q"); err != nil {
		return routineError(err)
	}
	if err := e.refreshObjective(ctx); err != nil {
		return routineError(err)
	}
	if e.objective != nil && e.objective.Title != title {
		return RoutineResult{OK: true, Reason: "objective changed"}
	}
	for elapsed := time.Duration(0); elapsed < 30*time.Second; elapsed += 2 * time.Second {
		if err := e.pause(ctx, 2*time.Second); err != nil {
			return routineError(err)
		}
		if err := e.refreshObjective(ctx); err != nil {
			return routineError(err)
		}
		if e.objective != nil && e.objective.Title != title {
			return RoutineResult{OK: true, Reason: "objective changed"}
		}
	}
	return RoutineResult{Reason: "Base Core placement not confirmed"}
}
