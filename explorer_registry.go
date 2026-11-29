package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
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
	{"exit_lander", "Find an airlock or exit and leave the starting lander.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.exitLander(ctx) }},
	{"look_around", "Turn eight times and collect nearby actors.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.lookAround(ctx) }},
	{"eat", "Eat from the configured hotbar key.", func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult {
		if err := e.eat(ctx); err != nil {
			return routineError(err)
		}
		if e.foodFailed {
			return RoutineResult{Reason: "vitals not restored"}
		}
		return RoutineResult{OK: true, Reason: "vitals restored"}
	}},
	{"gather_plant", "Gather the nearest plant.", func(ctx context.Context, e *explorer, a map[string]any) RoutineResult {
		p, err := e.playerLocation(ctx)
		if err != nil {
			return routineError(err)
		}
		target, ok := e.routineTarget(p, explorerIsPlant, 60, a)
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
	{"explore_frontier", "Visit one frontier cell.", func(ctx context.Context, e *explorer, a map[string]any) RoutineResult {
		return e.exploreFrontier(ctx, a)
	}},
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
	result := r.Run(ctx, e, args)
	row := explorerRoutineLog{Time: time.Now().Format(time.RFC3339Nano), Name: name, By: by, RoutineResult: result}
	e.lastRoutines = append(e.lastRoutines, row)
	if len(e.lastRoutines) > 5 {
		e.lastRoutines = e.lastRoutines[len(e.lastRoutines)-5:]
	}
	b, _ := json.Marshal(row)
	if err := explorerAppend(e.routinesPath(), b); err != nil {
		e.logf("explorer routine log write failed")
	}
	if !result.OK && ctx.Err() == nil {
		e.noteOnce("routine-"+name+"-"+result.Reason, "actions-needed", fmt.Sprintf("Routine %s failed: %s", name, result.Reason))
	}
	return result
}
func (e *explorer) routinesPath() string { return e.config.StateDir + "/explorer/routines.jsonl" }
func (e *explorer) indoor(p explorerPoint) bool {
	n := 0
	for _, a := range e.nearby {
		if (a.Kind == "building" || strings.Contains(strings.ToLower(a.Class), "building")) && explorerDistance(p, a.Loc) <= 15 {
			n++
		}
	}
	return n > 5
}

var landerExitName = regexp.MustCompile(`(?i)airlock|door|exit|hatch`)

func landerCandidates(p explorerPoint, actors []explorerActor) []explorerActor {
	var exact, backup []explorerActor
	for _, a := range actors {
		if explorerDistance(p, a.Loc) > 40 {
			continue
		}
		if landerExitName.MatchString(a.Class + " " + a.Name) {
			exact = append(exact, a)
		} else if a.Kind == "interactable" || a.Kind == "building" && strings.Contains(strings.ToLower(a.Name), "airlock") {
			backup = append(backup, a)
		}
	}
	cmp := func(a, b explorerActor) int {
		da, db := explorerDistance(p, a.Loc), explorerDistance(p, b.Loc)
		if da < db {
			return -1
		}
		if da > db {
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	}
	slices.SortFunc(exact, cmp)
	slices.SortFunc(backup, cmp)
	return append(exact, backup...)
}
func (e *explorer) exitLander(ctx context.Context) RoutineResult {
	start, err := e.playerLocation(ctx)
	if err != nil {
		return routineError(err)
	}
	result, err := e.tool(ctx, "nearby", map[string]any{"radius_m": 40, "limit": 200}, crewmateToolTimeout)
	if err != nil {
		return routineError(err)
	}
	actors, err := explorerActors(result)
	if err != nil {
		return routineError(err)
	}
	candidates := landerCandidates(start, actors)
	if len(candidates) == 0 {
		return RoutineResult{Reason: "no exit candidate", Evidence: map[string]any{"actors": len(actors)}}
	}
	before, _ := e.tool(ctx, "quests", nil, crewmateToolTimeout)
	tried := 0
	for _, a := range candidates {
		if tried >= 3 {
			break
		}
		tried++
		if _, err = e.tool(ctx, "look_at", map[string]any{"x": a.Loc.X, "y": a.Loc.Y, "z": a.Loc.Z}, crewmateToolTimeout); err != nil {
			continue
		}
		move, err := e.moveTimed(ctx, a.Loc, 1.5, 20)
		if err != nil {
			continue
		}
		if !move.reached {
			for _, angle := range []int{45, -45} {
				if _, err = e.tool(ctx, "turn", map[string]any{"yaw_deg": angle}, crewmateToolTimeout); err != nil {
					continue
				}
				if _, err = e.tool(ctx, "move", map[string]any{"direction": "forward", "seconds": 1.5}, 6500*time.Millisecond); err == nil {
					break
				}
			}
			move, err = e.moveTimed(ctx, a.Loc, 1.5, 20)
			if err != nil || !move.reached {
				continue
			}
		}
		if err = e.pressKey(ctx, "e"); err != nil {
			continue
		}
		if err = e.pause(ctx, 3*time.Second); err != nil {
			return routineError(err)
		}
		after, err := e.playerLocation(ctx)
		if err == nil && (explorerDistance(start, after) > 6 || after.Z < start.Z-0.5) {
			e.landerExited = true
			return RoutineResult{OK: true, Reason: "left lander", Evidence: map[string]any{"candidate": a.Name, "position": after, "attempts": tried}}
		}
		if before != nil {
			if now, qerr := e.tool(ctx, "quests", nil, crewmateToolTimeout); qerr == nil {
				b, _ := json.Marshal(before)
				n, _ := json.Marshal(now)
				if string(b) != string(n) {
					e.landerExited = true
					return RoutineResult{OK: true, Reason: "quest changed", Evidence: map[string]any{"candidate": a.Name, "attempts": tried}}
				}
			}
		}
	}
	return RoutineResult{Reason: "exit not confirmed", Evidence: map[string]any{"attempts": tried}}
}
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
	reached, err := e.travel(ctx, p, leg)
	if err != nil {
		return RoutineResult{Reason: "move unavailable", Evidence: map[string]any{"cancelled": err == errExplorerCancelled}}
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
	return RoutineResult{OK: reached, Reason: map[bool]string{true: "cell visited", false: "cell blocked"}[reached], Evidence: map[string]any{"cell": explorerCellKey(leg.cell.X, leg.cell.Y)}}
}
func (e *explorer) statusReport(ctx context.Context) RoutineResult {
	state, p, err := e.playerState(ctx)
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
