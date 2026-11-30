package main

// exit_lander: the two-stage airlock recipe verified by hand in game, and the
// policy that runs it while the player is inside the starting hub.

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
	"time"
)

const (
	explorerIndoorM     = 15.0 // this close to the hub centre counts as indoors
	explorerOutsideM    = 12.0 // farther than this after the exit is outside
	explorerDoorSearchM = 30.0
	explorerDoorReachM  = 2.5
	explorerOutwardM    = 6.0
	explorerWalkOutS    = 5.0
	explorerDoorWait    = 3 * time.Second
	explorerChamberWait = time.Second
	explorerChamberM    = 4.0
	explorerOuterTries  = 3
	explorerExitLimit   = 3
)

func explorerIsHub(a explorerActor) bool {
	return strings.Contains(a.Name+" "+a.Class, "BP_Hub_C")
}

func (e *explorer) indoor(p explorerPoint) bool {
	for _, a := range e.nearby {
		if explorerIsHub(a) && explorerDistance(p, a.Loc) <= explorerIndoorM {
			return true
		}
	}
	return false
}

// explorerAirlock picks the starting hub's door: its airlock by name, otherwise
// any custom door, nearest first.
func explorerAirlock(p explorerPoint, actors []explorerActor) (explorerActor, bool) {
	for _, want := range []string{"BP_Airlock_StartingHUB", "CrCustomDoor"} {
		var best explorerActor
		found, reach := false, explorerDoorSearchM
		for _, a := range actors {
			if d := explorerDistance(p, a.Loc); d <= reach && strings.Contains(a.Name+" "+a.Class, want) {
				best, found, reach = a, true, d
			}
		}
		if found {
			return best, true
		}
	}
	return explorerActor{}, false
}

// exitLander runs the recipe and pauses the explorer after repeated failures.
func (e *explorer) exitLander(ctx context.Context) RoutineResult {
	result := e.exitLanderStages(ctx)
	switch {
	case result.OK:
		e.landerExited = true
		e.exitFails = 0
	case ctx.Err() == nil && !inputLocked() && result.Reason != errExplorerDead.Error():
		if e.exitFails++; e.exitFails >= explorerExitLimit {
			e.exitFails = 0
			e.control.pauseSelf()
			if err := e.note("actions-needed", "exit_lander failed 3 times ("+result.Reason+"); explorer paused. Leave the lander by hand, then resume"); err != nil {
				e.logf("explorer note write failed")
			}
		}
	}
	return result
}

func (e *explorer) exitLanderStages(ctx context.Context) RoutineResult {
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
	var hub explorerPoint
	hubFound := false
	for _, a := range actors {
		if explorerIsHub(a) && (!hubFound || explorerDistance(start, a.Loc) < explorerDistance(start, hub)) {
			hub, hubFound = a.Loc, true
		}
	}
	if !hubFound {
		return RoutineResult{Reason: "hub not found", Evidence: map[string]any{"actors": len(actors)}}
	}
	if d := explorerDistance(start, hub); d > explorerOutsideM {
		return RoutineResult{OK: true, Reason: "already outside", Evidence: map[string]any{"hub_distance_m": d}}
	}
	door, ok := explorerAirlock(start, actors)
	if !ok {
		return RoutineResult{Reason: "airlock not found", Evidence: map[string]any{"actors": len(actors)}}
	}
	dx, dy := door.Loc.X-hub.X, door.Loc.Y-hub.Y
	length := math.Hypot(dx, dy)
	if length < 0.5 {
		return RoutineResult{Reason: "outward direction unknown"}
	}
	outward := explorerPoint{X: door.Loc.X + dx/length*explorerOutwardM, Y: door.Loc.Y + dy/length*explorerOutwardM, Z: door.Loc.Z}
	look := func(p explorerPoint) error {
		player, err := e.playerLocation(ctx)
		if err != nil {
			return err
		}
		// Player location is the capsule centre; aim just above it to keep the
		// interaction trace at eye level instead of pitching down at door feet.
		p.Z = player.Z + 0.1
		_, err = e.tool(ctx, "look_at", map[string]any{"x": p.X, "y": p.Y, "z": p.Z}, crewmateToolTimeout)
		return err
	}
	openDoor := func() error {
		if err := e.pressKey(ctx, "e"); err != nil {
			return err
		}
		return e.pause(ctx, explorerDoorWait)
	}
	questsBefore := e.questSnapshot(ctx)

	// Stage 1: the inner door.
	if err := look(door.Loc); err != nil {
		return routineError(err)
	}
	m, err := e.moveTimed(ctx, door.Loc, 0.5, 20)
	if err != nil {
		return routineError(err)
	}
	if !m.reached && (!m.located || explorerDistance(m.loc, door.Loc) > explorerDoorReachM) {
		return RoutineResult{Reason: "inner door unreachable", Evidence: map[string]any{"door": door.Name}}
	}
	if err := openDoor(); err != nil {
		return routineError(err)
	}

	// Stage 2: step into the chamber (this move gets stuck about 1 m in), then
	// face outward and open the outer door.
	if _, err := e.moveTimed(ctx, outward, 0.5, 5); err != nil {
		return routineError(err)
	}
	if err := e.pause(ctx, explorerChamberWait); err != nil {
		return routineError(err)
	}

	// Stages 2-3: operate the outer door and walk out. If still in the
	// chamber, repeat here without returning to the inner door.
	for attempt := 1; attempt <= explorerOuterTries; attempt++ {
		if err := look(outward); err != nil {
			return routineError(err)
		}
		if err := openDoor(); err != nil {
			return routineError(err)
		}
		if err := look(outward); err != nil {
			return routineError(err)
		}
		e.moving = true
		if _, err := e.tool(ctx, "move", map[string]any{"direction": "forward", "seconds": explorerWalkOutS}, time.Duration(explorerWalkOutS+5)*time.Second); err != nil {
			if ctx.Err() == nil {
				e.halt()
			}
			return routineError(err)
		}
		e.moving = false

		after, err := e.playerLocation(ctx)
		if errors.Is(err, errExplorerDead) {
			return routineError(err)
		}
		evidence := map[string]any{"door": door.Name, "outer_attempts": attempt}
		if err == nil {
			distance := explorerDistance(after, hub)
			evidence["position"], evidence["hub_distance_m"] = after, distance
			if distance > explorerOutsideM {
				return RoutineResult{OK: true, Reason: "left lander", Evidence: evidence}
			}
		}
		if now := e.questSnapshot(ctx); questsBefore != nil && now != nil && !bytes.Equal(questsBefore, now) {
			return RoutineResult{OK: true, Reason: "quest changed", Evidence: evidence}
		}
		if err != nil || explorerDistance(after, door.Loc) > explorerChamberM || attempt == explorerOuterTries {
			return RoutineResult{Reason: "exit not confirmed", Evidence: evidence}
		}
	}
	return RoutineResult{Reason: "exit not confirmed"}
}

// questSnapshot is the raw quest list, or nil when it cannot be read.
func (e *explorer) questSnapshot(ctx context.Context) []byte {
	result, err := e.tool(ctx, "quests", nil, crewmateToolTimeout)
	if err != nil {
		return nil
	}
	return result["objectives"]
}
