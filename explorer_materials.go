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
	"time"
)

const (
	explorerOreScanRadius = 500.0
	explorerOreFireLimit  = 40 * time.Second
)

type explorerDeposit struct {
	Kind   string        `json:"kind"`
	Loc    explorerPoint `json:"loc"`
	Source string        `json:"source,omitempty"`
}

func depositKey(d explorerDeposit) string {
	return fmt.Sprintf("deposit:%s:%d:%d:%d", d.Kind, int(math.Round(d.Loc.X)), int(math.Round(d.Loc.Y)), int(math.Round(d.Loc.Z)))
}

// ore_scan returns a JSON array, unlike the object returned by most game tools.
func (e *explorer) scanOre(ctx context.Context, kind string) ([]explorerDeposit, error) {
	args, _ := json.Marshal(map[string]any{"kind": strings.ToLower(kind), "radius_m": explorerOreScanRadius, "limit": 20})
	r := e.call(ctx, "ore_scan", args, crewmateToolTimeout)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	s, ok := explorerText(r)
	if bad, _ := r["isError"].(bool); bad {
		return nil, errors.New(s)
	}
	if !ok {
		return nil, errors.New("invalid ore_scan result")
	}
	var unavailable struct {
		Unavailable bool   `json:"unavailable"`
		Reason      string `json:"reason"`
	}
	if json.Unmarshal([]byte(s), &unavailable) == nil && unavailable.Unavailable {
		return nil, nil // no high-resolution actor is loaded here
	}
	var rows []struct {
		Kind   string          `json:"kind"`
		LocM   json.RawMessage `json:"loc_m"`
		Source string          `json:"source"`
	}
	if err := json.Unmarshal([]byte(s), &rows); err != nil {
		return nil, errors.New("invalid ore_scan deposits")
	}
	var deposits []explorerDeposit
	for _, row := range rows {
		loc, ok := explorerPointFrom(row.LocM, 1)
		if !ok || !strings.EqualFold(row.Kind, kind) || !finite(loc.X) || !finite(loc.Y) || !finite(loc.Z) {
			continue
		}
		d := explorerDeposit{Kind: strings.ToLower(kind), Loc: loc, Source: row.Source}
		deposits = append(deposits, d)
		if !e.knownDeposits[depositKey(d)] {
			b, _ := json.Marshal(map[string]any{"t": e.now().Unix(), "kind": d.Kind, "loc": d.Loc, "source": d.Source})
			if err := explorerAppend(e.mapPath(), b); err != nil {
				return nil, err
			}
			e.knownDeposits[depositKey(d)] = true
			e.deposits = append(e.deposits, d)
		}
	}
	for _, deposit := range deposits {
		if !e.tried[depositKey(deposit)] {
			e.oreLastHitCell = e.visited()
			break
		}
	}
	return deposits, nil
}

// The scan sees only loaded high-resolution ore actors. Keep moving through
// new cells, expanding the search ring after a configurable number of misses.
func (e *explorer) widenOreFrontier() error {
	if e.neededOre() == "" || e.config.OreWidenCells == 0 || e.visited()-e.oreLastHitCell < e.config.OreWidenCells {
		return nil
	}
	radius := min(10000, 200*e.grid.CellM, e.grid.RadiusM+e.config.OreWidenM)
	if radius <= e.grid.RadiusM {
		return nil
	}
	wider := newExplorerGrid(e.grid.Home, e.grid.CellM, radius)
	for key, cell := range e.grid.Cells {
		wider.Cells[key] = cell
	}
	e.grid = wider
	e.oreLastHitCell = e.visited()
	return e.saveGrid()
}

// A frontier move is capped at 20 seconds while searching, allowing a fresh
// scan between legs as high-resolution ore actors stream in.
func (e *explorer) travelOreFrontier(ctx context.Context, from explorerPoint, leg explorerLeg) (reached, found bool, err error) {
	for step := 0; step < 8; step++ {
		move, moveErr := e.moveTimed(ctx, leg.target, 2, 20)
		if moveErr != nil {
			return false, false, moveErr
		}
		kind := e.neededOre()
		if kind != "" {
			hits, scanErr := e.scanOre(ctx, kind)
			if scanErr != nil {
				return false, false, scanErr
			}
			for _, hit := range hits {
				if !e.tried[depositKey(hit)] {
					return false, true, nil
				}
			}
		}
		if move.reached {
			return true, false, nil
		}
		if !move.located || explorerDistance(from, move.loc) < 1 {
			reached, err := e.travel(ctx, from, leg)
			return reached, false, err
		}
		from = move.loc
	}
	return false, false, nil
}

func (e *explorer) neededOre() string {
	if e.objective == nil || !strings.Contains(strings.ToLower(e.objective.Title), "basic building materials") {
		return ""
	}
	for _, kind := range []string{"Titanium", "Wolfram"} {
		if task, ok := e.objective.materialTask(kind); ok && task.Target > 0 && !task.Done {
			return kind
		}
	}
	return ""
}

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
	if kind := e.neededOre(); kind != "" {
		task, _ := e.objective.materialTask(kind)
		hits, err := e.scanOre(ctx, kind)
		if err != nil {
			return routineError(err)
		}
		p, err := e.playerLocation(ctx)
		if err != nil {
			return routineError(err)
		}
		candidates := append([]explorerDeposit(nil), hits...)
		candidates = append(candidates, e.deposits...)
		slices.SortFunc(candidates, func(a, b explorerDeposit) int {
			return cmpFloat(explorerDistance(p, a.Loc), explorerDistance(p, b.Loc))
		})
		for _, deposit := range candidates {
			if deposit.Kind != strings.ToLower(kind) || e.tried[depositKey(deposit)] {
				continue
			}
			if err := e.mineMaterialOre(ctx, deposit, task.Cur); err != nil {
				return routineError(err)
			}
			return RoutineResult{OK: true, Reason: kind + " counter advanced"}
		}
		return RoutineResult{OK: true, Reason: kind + " deposit search continuing"}
	}
	for _, kind := range []string{"Titanium", "Wolfram"} {
		task, ok := e.objective.materialTask(kind)
		if !ok || task.Target == 0 || !task.Done {
			return RoutineResult{Reason: kind + " counter unavailable"}
		}
	}
	if r := e.enterLander(ctx); !r.OK {
		return r
	}
	return e.openPrinter(ctx)
}

func cmpFloat(a, b float64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func (e *explorer) mineMaterialOre(ctx context.Context, deposit explorerDeposit, before int) error {
	key := depositKey(deposit)
	reached, err := e.walkTo(ctx, deposit.Loc, explorerMineStopM, explorerMineDetours, e.control.currentGeneration())
	if err != nil {
		return err
	}
	if !reached {
		e.tried[key] = true
		return fmt.Errorf("%s deposit unreachable", deposit.Kind)
	}
	_, err = e.tool(ctx, "look_at", map[string]any{"x": deposit.Loc.X, "y": deposit.Loc.Y, "z": deposit.Loc.Z - 0.7}, crewmateToolTimeout)
	if err != nil {
		return err
	}
	// A disappearing mesh is not proof: only the HUD counter confirms collection.
	finished, err := e.fireMaterialHarvester(ctx, func() (bool, error) {
		if err := e.refreshObjective(ctx); err != nil {
			return false, err
		}
		if task, ok := e.objective.materialTask(deposit.Kind); ok && task.Cur > before {
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	e.tried[key] = true
	if !finished {
		return fmt.Errorf("%s deposit gave no counter progress", deposit.Kind)
	}
	return nil
}

func (e *explorer) fireMaterialHarvester(ctx context.Context, advanced func() (bool, error)) (bool, error) {
	if e.config.HarvestSeconds <= 0 {
		return false, errors.New("harvest disabled")
	}
	if err := e.pressKey(ctx, "1"); err != nil {
		return false, err
	}
	if err := e.pause(ctx, time.Second); err != nil {
		return false, err
	}
	remaining := min(explorerOreFireLimit, time.Duration(e.config.HarvestSeconds)*time.Second)
	for burst := 1; remaining > 0; burst++ {
		fire := min(remaining, 3*time.Second)
		if err := e.fireInput(ctx, fire); err != nil {
			return false, err
		}
		remaining -= fire
		if ok, err := advanced(); ok || err != nil {
			return ok, err
		}
		if burst%2 == 0 && remaining > 0 {
			if err := e.pause(ctx, 5*time.Second); err != nil {
				return false, err
			}
		}
	}
	return false, nil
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
