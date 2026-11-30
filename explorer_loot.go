package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const explorerStorageClass = "BP_PersonalStorage_NonDeconstructible_C"

func explorerIsDrop(a explorerActor) bool {
	return strings.Contains(a.Class+" "+a.Name, "BP_DeathDropItem")
}
func explorerIsStorage(a explorerActor) bool {
	return strings.Contains(a.Class+" "+a.Name, explorerStorageClass)
}

func (e *explorer) nearLander(ctx context.Context, p explorerPoint) bool {
	if e.indoor(p) {
		return true
	}
	result, err := e.tool(ctx, "nearby", map[string]any{"radius_m": 20, "limit": 200}, crewmateToolTimeout)
	if err != nil {
		return false
	}
	actors, err := explorerActors(result)
	if err != nil {
		return false
	}
	for _, a := range actors {
		if explorerIsHub(a) && explorerDistance(p, a.Loc) <= explorerIndoorM {
			return true
		}
	}
	return false
}

func (e *explorer) lootContainer(ctx context.Context, target explorerActor) RoutineResult {
	start, err := e.playerLocation(ctx)
	if err != nil {
		return routineError(err)
	}
	angle := math.Atan2(start.Y-target.Loc.Y, start.X-target.Loc.X)
	if explorerDistance(start, target.Loc) < .2 {
		angle = 0
	}
	for heading := range 4 {
		a := angle + float64(heading)*math.Pi/2
		stand := explorerPoint{X: target.Loc.X + 1.5*math.Cos(a), Y: target.Loc.Y + 1.5*math.Sin(a), Z: target.Loc.Z}
		reached, err := e.walkTo(ctx, stand, .4, 0, e.control.currentGeneration())
		if err != nil {
			return routineError(err)
		}
		if !reached {
			continue
		}
		if _, err := e.tool(ctx, "look_at", map[string]any{"x": target.Loc.X, "y": target.Loc.Y, "z": target.Loc.Z}, crewmateToolTimeout); err != nil {
			return routineError(err)
		}
		result := e.takeContainer(ctx, target)
		if result.OK || result.Reason != "drop still present" {
			return result
		}
	}
	return RoutineResult{Reason: "container unreachable or drop still present"}
}

// takeContainer always closes the storage UI, including on interruptions.
func (e *explorer) takeContainer(ctx context.Context, target explorerActor) (out RoutineResult) {
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), crewmateToolTimeout)
		defer cancel()
		if err := e.pressKey(closeCtx, "q"); err != nil && out.OK {
			out = routineError(err)
		}
	}()
	if err := e.pressKey(ctx, "e"); err != nil {
		return routineError(err)
	}
	if err := e.pause(ctx, time.Second); err != nil {
		return routineError(err)
	}
	if err := e.pressKey(ctx, "f"); err != nil {
		return routineError(err)
	}
	if err := e.pause(ctx, 700*time.Millisecond); err != nil {
		return routineError(err)
	}
	if !explorerIsDrop(target) {
		if index, ok := explorerFoodIndex(e.config.FoodKey); ok {
			items := e.config.FoodItems
			if items == "" {
				items = "Food,Bar,Chew,Fluid,Gel,Polifruit,Hydrobulb"
			}
			for _, item := range strings.Split(items, ",") {
				item = strings.TrimSpace(item)
				if item == "" {
					continue
				}
				assigned, err := e.tool(ctx, "hotbar_assign", map[string]any{"item": item, "index": index}, crewmateToolTimeout)
				if err != nil {
					if explorerToolDisabled(err) {
						break
					}
					if strings.Contains(strings.ToLower(err.Error()), "matching consumable not found") {
						continue
					}
					return routineError(err)
				}
				if string(assigned["assigned"]) == "true" {
					return RoutineResult{OK: true, Reason: "food found"}
				}
			}
		}
		return RoutineResult{OK: true, Reason: "unverified"}
	}
	result, err := e.tool(ctx, "death_site", map[string]any{"radius_m": explorerDeathDropM}, crewmateToolTimeout)
	if err != nil {
		return routineError(err)
	}
	var drops []struct {
		Class, Name string
		LocM        json.RawMessage `json:"loc_m"`
		Loc         json.RawMessage `json:"loc"`
	}
	if raw := strings.TrimSpace(string(result["drops"])); raw != "{}" && json.Unmarshal(result["drops"], &drops) != nil {
		return RoutineResult{Reason: "invalid death drops"}
	}
	for _, drop := range drops {
		loc, ok := explorerPointFrom(drop.LocM, 1)
		if !ok {
			loc, ok = explorerPointFrom(drop.Loc, 100)
		}
		if ok && explorerDistance(loc, target.Loc) < .75 {
			return RoutineResult{Reason: "drop still present"}
		}
	}
	return RoutineResult{OK: true, Reason: "drop disappeared"}
}

func (e *explorer) findContainer(ctx context.Context, args map[string]any) (explorerActor, error) {
	p, err := e.playerLocation(ctx)
	if err != nil {
		return explorerActor{}, err
	}
	result, err := e.tool(ctx, "nearby", map[string]any{"radius_m": 60, "limit": 200}, crewmateToolTimeout)
	if err != nil {
		return explorerActor{}, err
	}
	actors, err := explorerActors(result)
	if err != nil {
		return explorerActor{}, err
	}
	filter, _ := args["class"].(string)
	near, hasNear := args["near"].(string)
	if hasNear {
		if _, err := fmt.Sscanf(near, "%f,%f", &p.X, &p.Y); err != nil {
			return explorerActor{}, errors.New("invalid near coordinates")
		}
	}
	best, distance := explorerActor{}, math.Inf(1)
	for _, a := range actors {
		if !explorerIsDrop(a) && !explorerIsStorage(a) {
			continue
		}
		if filter != "" && !strings.Contains(a.Class+" "+a.Name, filter) {
			continue
		}
		if d := explorerDistance(p, a.Loc); d < distance {
			best, distance = a, d
		}
	}
	if math.IsInf(distance, 1) {
		return best, errors.New("container not found")
	}
	return best, nil
}

func (e *explorer) getFood(ctx context.Context) RoutineResult {
	p, err := e.playerLocation(ctx)
	if err != nil {
		return routineError(err)
	}
	if !e.nearLander(ctx, p) {
		return RoutineResult{Reason: explorerNoFood}
	}
	result, err := e.tool(ctx, "nearby", map[string]any{"radius_m": 30, "limit": 200}, crewmateToolTimeout)
	if err != nil {
		return routineError(err)
	}
	actors, err := explorerActors(result)
	if err != nil {
		return routineError(err)
	}
	count := 0
	for _, a := range actors {
		if explorerIsStorage(a) {
			count++
			_ = e.lootContainer(ctx, a)
		}
	}
	if count == 0 {
		return RoutineResult{Reason: explorerNoFood}
	}
	if err := e.eat(ctx); err != nil {
		return routineError(err)
	}
	if e.foodFailed {
		return RoutineResult{Reason: explorerNoFood}
	}
	return RoutineResult{OK: true, Reason: "fed from storage"}
}
