package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func (o *explorerObjective) materialTask(ore string) (explorerTask, bool) {
	if o == nil {
		return explorerTask{}, false
	}
	for _, task := range o.Tasks {
		if strings.Contains(strings.ToLower(task.Text), strings.ToLower(ore)) && strings.Contains(strings.ToLower(task.Text), "ore") {
			return task, true
		}
	}
	return explorerTask{}, false
}

// materialsQuest follows the HUD counters, which can advance without a title change.
func (e *explorer) materialsQuest(ctx context.Context) RoutineResult {
	if e.config.InputDisplay == "" {
		return RoutineResult{Reason: "private input display required"}
	}
	if err := e.refreshObjective(ctx); err != nil {
		return routineError(err)
	}
	for _, ore := range []string{"Titanium", "Wolfram"} {
		for attempts := 0; attempts < 12; attempts++ {
			task, found := e.objective.materialTask(ore)
			if !found || task.Target == 0 {
				return RoutineResult{Reason: ore + " counter unavailable"}
			}
			if task.Done {
				break
			}
			if err := e.mineMaterialOre(ctx, ore, task.Cur); err != nil {
				return routineError(err)
			}
			if err := e.refreshObjective(ctx); err != nil {
				return routineError(err)
			}
			if next, ok := e.objective.materialTask(ore); ok && next.Cur <= task.Cur {
				// The actor may disappear before the HUD updates; retry on the next stop.
				return RoutineResult{Reason: ore + " counter did not advance"}
			}
		}
		if task, _ := e.objective.materialTask(ore); !task.Done {
			return RoutineResult{Reason: ore + " target not reached"}
		}
	}
	if r := e.enterLander(ctx); !r.OK {
		return r
	}
	return e.openPrinter(ctx)
}

func (e *explorer) mineMaterialOre(ctx context.Context, kind string, before int) error {
	p, err := e.playerLocation(ctx)
	if err != nil {
		return err
	}
	actors, err := e.mineActors(ctx, kind)
	if err != nil {
		return err
	}
	// Prefer an ordinary ore when it is nearer; otherwise use crater chunks.
	var best explorerActor
	reach := explorerMineSearchM
	found := false
	for _, actor := range actors {
		if e.tried[actor.Name] || !explorerMatches(actor, kind) {
			continue
		}
		d := explorerDistance(p, actor.Loc)
		if d < reach {
			best, reach, found = actor, d, true
		}
	}
	if !found {
		return fmt.Errorf("%s ore not found", kind)
	}
	reached, err := e.approachOre(ctx, best)
	if err != nil {
		return err
	}
	if !reached {
		e.tried[best.Name] = true
		return fmt.Errorf("%s ore unreachable", kind)
	}
	// The crater chunks need a lower aim point than the Meteorite Heart ore.
	_, err = e.tool(ctx, "look_at", map[string]any{"x": best.Loc.X, "y": best.Loc.Y, "z": best.Loc.Z + 0.5}, crewmateToolTimeout)
	if err != nil {
		return err
	}
	finished, err := e.fireHarvester(ctx, func() (bool, error) {
		if err := e.refreshObjective(ctx); err != nil {
			return false, err
		}
		if task, ok := e.objective.materialTask(kind); ok && task.Cur > before {
			return true, nil
		}
		now, err := e.mineActors(ctx, kind)
		if err != nil {
			return false, err
		}
		return !slices.ContainsFunc(now, func(a explorerActor) bool { return a.Name == best.Name }), nil
	})
	if err != nil {
		return err
	}
	if !finished {
		return fmt.Errorf("%s ore gave no result", kind)
	}
	e.tried[best.Name] = true
	return nil
}

func (e *explorer) printerLocation(ctx context.Context) (explorerPoint, error) {
	result, err := e.tool(ctx, "printer_state", nil, crewmateToolTimeout)
	if err != nil {
		return explorerPoint{}, err
	}
	if string(result["printer_valid"]) != "true" {
		return explorerPoint{}, errors.New("printer unavailable")
	}
	var p explorerPoint
	if err := json.Unmarshal(result["loc_m"], &p); err != nil {
		return p, errors.New("printer location unavailable")
	}
	return p, nil
}

func (e *explorer) eyeLook(ctx context.Context, p explorerPoint) error {
	player, err := e.playerLocation(ctx)
	if err != nil {
		return err
	}
	_, err = e.tool(ctx, "look_at", map[string]any{"x": p.X, "y": p.Y, "z": player.Z + 0.1}, crewmateToolTimeout)
	return err
}

func (e *explorer) enterLander(ctx context.Context) RoutineResult {
	printer, err := e.printerLocation(ctx)
	if err != nil {
		return routineError(err)
	}
	p, err := e.playerLocation(ctx)
	if err != nil {
		return routineError(err)
	}
	result, err := e.tool(ctx, "nearby", map[string]any{"radius_m": 400, "limit": 200, "filter": "Airlock_StartingHUB"}, crewmateToolTimeout)
	if err != nil {
		return routineError(err)
	}
	actors, err := explorerActors(result)
	if err != nil {
		return routineError(err)
	}
	var door explorerActor
	ok, nearest := false, explorerMineSearchM
	for _, actor := range actors {
		if explorerMatches(actor, "Airlock_StartingHUB") {
			if d := explorerDistance(p, actor.Loc); d < nearest {
				door, nearest, ok = actor, d, true
			}
		}
	}
	if !ok {
		return RoutineResult{Reason: "airlock not found"}
	}
	dx, dy := door.Loc.X-printer.X, door.Loc.Y-printer.Y
	length := math.Hypot(dx, dy)
	if length < 0.5 {
		return RoutineResult{Reason: "airlock direction unknown"}
	}
	outer := explorerPoint{X: door.Loc.X + 3*dx/length, Y: door.Loc.Y + 3*dy/length, Z: door.Loc.Z}
	inner := explorerPoint{X: door.Loc.X - 3*dx/length, Y: door.Loc.Y - 3*dy/length, Z: door.Loc.Z}
	for _, target := range []explorerPoint{outer, door.Loc} {
		reached, err := e.walkTo(ctx, target, 1, explorerMineDetours, e.control.currentGeneration())
		if err != nil {
			return routineError(err)
		}
		if !reached {
			return RoutineResult{Reason: "airlock approach blocked"}
		}
		if err := e.eyeLook(ctx, door.Loc); err != nil {
			return routineError(err)
		}
		if err := e.pressKey(ctx, "e"); err != nil {
			return routineError(err)
		}
		if err := e.pause(ctx, explorerDoorWait); err != nil {
			return routineError(err)
		}
	}
	reached, err := e.walkTo(ctx, inner, 1, explorerMineDetours, e.control.currentGeneration())
	if err != nil {
		return routineError(err)
	}
	if !reached {
		return RoutineResult{Reason: "inner airlock blocked"}
	}
	reached, err = e.walkTo(ctx, printer, 2, explorerMineDetours, e.control.currentGeneration())
	if err != nil {
		return routineError(err)
	}
	if !reached {
		return RoutineResult{Reason: "printer unreachable"}
	}
	return RoutineResult{OK: true, Reason: "entered lander"}
}

func (e *explorer) openPrinter(ctx context.Context) RoutineResult {
	printer, err := e.printerLocation(ctx)
	if err != nil {
		return routineError(err)
	}
	if err := e.eyeLook(ctx, printer); err != nil {
		return routineError(err)
	}
	if err := e.pressKey(ctx, "e"); err != nil {
		return routineError(err)
	}
	if err := e.pause(ctx, explorerChamberWait); err != nil {
		return routineError(err)
	}
	if e.screenshot == nil {
		return RoutineResult{Reason: "screenshot unavailable"}
	}
	image, err := e.screenshot(ctx)
	if err != nil {
		return routineError(err)
	}
	path := filepath.Join(e.config.StateDir, "explorer", "printer-ui.png")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return routineError(err)
	}
	if err := os.WriteFile(path, image, 0600); err != nil {
		return routineError(err)
	}
	e.noteOnce("printer-ui-recipe", "actions-needed", "printer UI recipe needed")
	e.control.pauseSelf()
	return RoutineResult{OK: true, Reason: "printer UI opened", Evidence: map[string]any{"screenshot": path}}
}
