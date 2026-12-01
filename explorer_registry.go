package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type Routine struct {
	Name, Help string
	Run        func(context.Context, *explorer, map[string]any) RoutineResult
}
type RoutineResult struct {
	OK       bool           `json:"ok"`
	Reason   string         `json:"reason"`
	Evidence map[string]any `json:"evidence,omitempty"`
}
type explorerRoutineLog struct {
	Time string `json:"t"`
	Name string `json:"name"`
	By   string `json:"by"`
	RoutineResult
}

var explorerRoutines = []Routine{
	{"exit_lander", "Leave the starting lander through both airlock doors.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.exitLander(ctx) }},
	{"look_around", "Turn eight times and collect nearby actors.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.lookAround(ctx) }},
	{"eat", "Assign and use a consumable from inventory.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult {
		if err := e.eat(ctx); err != nil {
			return routineError(err)
		}
		if e.foodFailed {
			return RoutineResult{Reason: explorerNoFood}
		}
		return RoutineResult{OK: true, Reason: "vitals restored"}
	}},
	{"get_food", "Loot lander storage and eat.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.getFood(ctx) }},
	{"loot_container", "Approach and take all from a nearby storage or death drop.", func(ctx context.Context, e *explorer, a map[string]any) RoutineResult {
		target, err := e.findContainer(ctx, a)
		if err != nil {
			return routineError(err)
		}
		return e.lootContainer(ctx, target)
	}},
	{"gather_plant", "Gather the nearest plant.", func(ctx context.Context, e *explorer, a map[string]any) RoutineResult {
		p, err := e.playerLocation(ctx)
		if err != nil {
			return routineError(err)
		}
		target, ok := e.plantTarget(p, a)
		if !ok {
			return RoutineResult{Reason: "plant not found"}
		}
		before := e.actions["gather_plant gave nothing"]
		if err := e.gatherPlant(ctx, target); err != nil {
			return routineError(err)
		}
		if e.actions["gather_plant gave nothing"] > before {
			return RoutineResult{Reason: "inventory did not grow", Evidence: map[string]any{"target": target.Name}}
		}
		return RoutineResult{OK: true, Reason: "gathered", Evidence: map[string]any{"target": target.Name}}
	}},
	{"harvest_nearest_ore", "Harvest the nearest needed ore.", func(ctx context.Context, e *explorer, a map[string]any) RoutineResult {
		p, err := e.playerLocation(ctx)
		if err != nil {
			return routineError(err)
		}
		target, ok := e.routineTarget(p, explorerIsOre, explorerOreReachM, a)
		if !ok {
			return RoutineResult{Reason: "ore not found"}
		}
		before := e.actions["harvest_nearest_ore gave nothing"]
		if err := e.harvestNearestOre(ctx, target); err != nil {
			return routineError(err)
		}
		if e.actions["harvest_nearest_ore gave nothing"] > before {
			return RoutineResult{Reason: "harvest gave nothing", Evidence: map[string]any{"target": target.Name}}
		}
		return RoutineResult{OK: true, Reason: "harvested", Evidence: map[string]any{"target": target.Name}}
	}},
	{"mine_target", "Mine preferred ores until the quest title changes or an ore disappears (args: filter, prefer).", func(ctx context.Context, e *explorer, a map[string]any) RoutineResult { return e.mineTarget(ctx, a) }},
	{"materials_quest", "Mine Titanium and Wolfram to the HUD targets, then open the lander printer.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.materialsQuest(ctx) }},
	{"enter_lander", "Enter the starting lander through the airlock.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.enterLander(ctx) }},
	{"open_printer", "Open the Basic Item Printer and save its UI screenshot.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.openPrinter(ctx) }},
	{"place_base_core", "Place the Base Core from the building menu on the private display.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.placeBaseCore(ctx) }},
	{"explore_frontier", "Visit one frontier cell.", func(ctx context.Context, e *explorer, a map[string]any) RoutineResult {
		return e.exploreFrontier(ctx, a)
	}},
	{"unstuck", "Use the in-game Unstuck dialog and respawn at the lander.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.unstuck(ctx) }},
	{"status_report", "Read vitals, location, quests, and recent routines.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.statusReport(ctx) }},
}

func routineError(err error) RoutineResult {
	if err != nil {
		return RoutineResult{Reason: err.Error()}
	}
	return RoutineResult{OK: true, Reason: "completed"}
}
func (e *explorer) routineTarget(p explorerPoint, match func(explorerActor) bool, reach float64, args map[string]any) (explorerActor, bool) {
	if name, _ := args["name"].(string); name != "" {
		for _, a := range e.nearby {
			if a.Name == name && match(a) && explorerDistance(p, a.Loc) <= reach {
				return a, true
			}
		}
		return explorerActor{}, false
	}
	return e.nearestTarget(p, match, reach)
}
func explorerRoutine(name string) (Routine, bool) {
	for _, r := range explorerRoutines {
		if r.Name == name {
			return r, true
		}
	}
	return Routine{}, false
}
func (e *explorer) runRoutine(ctx context.Context, name string, args map[string]any, by string) RoutineResult {
	r, ok := explorerRoutine(name)
	if !ok {
		return RoutineResult{Reason: "unknown routine"}
	}
	if name != "status_report" && inputLocked() { // status_report only reads
		return RoutineResult{Reason: inputLockMessage}
	}
	if args == nil {
		args = map[string]any{}
	}
	var result RoutineResult
	// recover_from_death handles deaths itself; status_report only reads.
	if name == "status_report" || name == "recover_from_death" || name == "unstuck" {
		result = r.Run(ctx, e, args)
	} else {
		watched, endWatch := e.watchDeath(ctx)
		result = r.Run(watched, e, args)
		if endWatch() || !result.OK && result.Reason == errExplorerDead.Error() {
			e.died = true
			if e.moving {
				e.halt()
			}
			result = RoutineResult{Reason: errExplorerDead.Error()}
		}
	}
	// A pause's cancellation is not the routine failing.
	if !result.OK && result.Reason != errExplorerDead.Error() && errors.Is(context.Cause(ctx), errExplorerInterrupted) {
		result.Reason = errExplorerInterrupted.Error()
	}
	if e.osInputCalls > e.lastOSInputChecked {
		e.lastOSInputChecked = e.osInputCalls
		if e.refocus == nil || ctx.Err() != nil || result.Reason == errExplorerDead.Error() || result.Reason == errExplorerInterrupted.Error() {
			// Ignore input interrupted by a pause, death, or disabled refocus.
		} else if result.OK {
			e.noEffectInput = 0
		} else {
			e.noEffectInput++
			if e.noEffectInput >= 3 {
				e.noEffectInput = 0
				if err := e.refocus(ctx); err != nil {
					e.logf("explorer refocus: %v", err)
				}
			}
		}
	}
	row := explorerRoutineLog{Time: time.Now().Format(time.RFC3339Nano), Name: name, By: by, RoutineResult: result}
	e.lastRoutines = append(e.lastRoutines, row)
	if len(e.lastRoutines) > 5 {
		e.lastRoutines = e.lastRoutines[len(e.lastRoutines)-5:]
	}
	e.publish()
	b, _ := json.Marshal(row)
	if err := explorerAppend(e.routinesPath(), b); err != nil {
		e.logf("explorer routine log write failed")
	}
	// A death and missing food have their own notes.
	if !result.OK && ctx.Err() == nil && result.Reason != errExplorerDead.Error() && result.Reason != explorerNoFood && result.Reason != explorerFoodKeyFailed {
		e.noteOnce("routine-"+name+"-"+result.Reason, "actions-needed", fmt.Sprintf("Routine %s failed: %s", name, result.Reason))
	}
	return result
}
func (e *explorer) routinesPath() string { return e.config.StateDir + "/explorer/routines.jsonl" }
func (e *explorer) lookAround(ctx context.Context) RoutineResult {
	seen := map[string]explorerActor{}
	for range 8 {
		if _, err := e.tool(ctx, "turn", map[string]any{"yaw_deg": 45}, crewmateToolTimeout); err != nil {
			return routineError(err)
		}
		result, err := e.tool(ctx, "nearby", map[string]any{"radius_m": 60, "limit": 200}, crewmateToolTimeout)
		if err != nil {
			return routineError(err)
		}
		actors, err := explorerActors(result)
		if err != nil {
			return routineError(err)
		}
		for _, a := range actors {
			seen[a.Name] = a
		}
	}
	actors := make([]explorerActor, 0, len(seen))
	for _, a := range seen {
		actors = append(actors, a)
	}
	slices.SortFunc(actors, func(a, b explorerActor) int { return strings.Compare(a.Name, b.Name) })
	e.nearby = actors
	_ = e.recordActors(actors)
	rows := make([]map[string]any, 0, len(actors))
	for _, a := range actors {
		rows = append(rows, map[string]any{"class": a.Class, "name": a.Name, "kind": a.Kind, "loc": a.Loc})
	}
	return RoutineResult{OK: true, Reason: "surveyed", Evidence: map[string]any{"actors": rows}}
}
func (e *explorer) exploreFrontier(ctx context.Context, args map[string]any) RoutineResult {
	p, ok := args["from"].(explorerPoint)
	if !ok {
		var err error
		p, err = e.playerLocation(ctx)
		if err != nil {
			return routineError(err)
		}
	}
	frontier := e.grid.frontier(p, e.jitter)
	if len(frontier) == 0 {
		return RoutineResult{OK: true, Reason: "complete"}
	}
	leg := e.nextLeg(ctx, p, frontier)
	var reached, found bool
	var err error
	if e.neededOre() != "" {
		reached, found, err = e.travelOreFrontier(ctx, p, leg)
	} else {
		reached, err = e.travel(ctx, p, leg)
	}
	if err != nil {
		return RoutineResult{Reason: "move unavailable", Evidence: map[string]any{"cancelled": err == errExplorerCancelled}}
	}
	if found {
		return e.materialsQuest(ctx)
	}
	if reached {
		leg.cell.Visited = true
	} else {
		leg.cell.Blocked = true
		e.actions["blocked cell"]++
	}
	if err := e.saveGrid(); err != nil {
		return routineError(err)
	}
	if err := e.widenOreFrontier(); err != nil {
		return routineError(err)
	}
	return RoutineResult{OK: reached, Reason: map[bool]string{true: "cell visited", false: "cell blocked"}[reached], Evidence: map[string]any{"cell": explorerCellKey(leg.cell.X, leg.cell.Y)}}
}
func (e *explorer) statusReport(ctx context.Context) RoutineResult {
	state, p, err := e.playerState(ctx)
	if errors.Is(err, errExplorerDead) {
		return RoutineResult{OK: true, Reason: "status", Evidence: map[string]any{"dead": true}}
	}
	if err != nil {
		return routineError(err)
	}
	quests := any("unavailable")
	if q, err := e.tool(ctx, "quests", nil, crewmateToolTimeout); err == nil {
		quests = q
	}
	recent := make([]map[string]any, 0, len(e.lastRoutines))
	for _, r := range e.lastRoutines {
		recent = append(recent, map[string]any{"t": r.Time, "name": r.Name, "by": r.By, "ok": r.OK, "reason": r.Reason})
	}
	return RoutineResult{OK: true, Reason: "status", Evidence: map[string]any{"vitals": explorerVitals(state), "location": p, "quests": quests, "last_routines": recent}}
}
