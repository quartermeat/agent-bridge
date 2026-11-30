package main

import (
	"strings"
	"testing"
)

func TestExplorerEatViaHotbar(t *testing.T) {
	g := &explorerGame{hydration: []float64{10}}
	g.hook = func(name string, args map[string]any) (any, bool) {
		switch name {
		case "hotbar_assign":
			if args["index"] != float64(3) || args["item"] != "Food" {
				t.Fatalf("assign %v", args)
			}
			return map[string]any{"assigned": true, "item": "Survival Food Pack", "count": 2, "index": 3}, true
		case "hotbar_use":
			return map[string]any{"activated": true, "index": 3, "vitals_before": map[string]any{"hydration": 6, "calories": 8}, "vitals_after": map[string]any{"hydration": 41, "calories": 33}}, true
		}
		return nil, false
	}
	e := explorerHarness(t, g)
	if r := e.runRoutine(explorerTestContext(t), "eat", nil, "operator"); !r.OK || e.foodFailed {
		t.Fatalf("eat %+v", r)
	}
	if len(g.calls("hotbar_assign")) != 1 || len(g.calls("hotbar_use")) != 1 || g.sequence("key") != "" {
		t.Fatalf("calls %s", g.sequence("hotbar_assign", "hotbar_use", "key"))
	}
}

func TestExplorerInGameInput(t *testing.T) {
	check := func(t *testing.T, g *explorerGame, want map[string]int) {
		t.Helper()
		if got := g.sequence("key", "click"); got != "" {
			t.Fatalf("OS input: %s", got)
		}
		for name, count := range want {
			if got := len(g.calls(name)); got != count {
				t.Fatalf("%s calls=%d, want %d", name, got, count)
			}
		}
	}
	t.Run("exit_lander", func(t *testing.T) {
		g := explorerHubGame(&explorerHubWorld{})
		e := explorerHarness(t, g)
		e.config.OSInput = false
		if r := e.runRoutine(explorerTestContext(t), "exit_lander", nil, "operator"); !r.OK {
			t.Fatal(r)
		}
		check(t, g, map[string]int{"input_action": 2})
	})
	t.Run("eat", func(t *testing.T) {
		g := &explorerGame{hydration: []float64{10}}
		g.hook = func(name string, _ map[string]any) (any, bool) {
			switch name {
			case "hotbar_assign":
				return map[string]any{"assigned": true}, true
			case "hotbar_use":
				return map[string]any{"vitals_before": map[string]any{"hydration": 10}, "vitals_after": map[string]any{"hydration": 80}}, true
			}
			return nil, false
		}
		e := explorerHarness(t, g)
		e.config.OSInput = false
		e.config.FoodItems = "Food"
		if r := e.runRoutine(explorerTestContext(t), "eat", nil, "operator"); !r.OK {
			t.Fatal(r)
		}
		check(t, g, map[string]int{"hotbar_assign": 1, "hotbar_use": 1})
	})
	t.Run("loot_container", func(t *testing.T) {
		g := &explorerGame{x: 2, actors: []any{explorerTestActor("BP_DeathDropItem_Scientist_C", "corpse", "interactable", 0, 0)}}
		g.hook = func(name string, _ map[string]any) (any, bool) {
			if name == "death_site" {
				return map[string]any{"drops": []any{}}, true
			}
			return nil, false
		}
		e := explorerHarness(t, g)
		e.config.OSInput = false
		if r := e.runRoutine(explorerTestContext(t), "loot_container", map[string]any{"class": "BP_DeathDropItem"}, "operator"); !r.OK {
			t.Fatal(r)
		}
		check(t, g, map[string]int{"input_action": 1, "ui_take_all": 1, "ui_close": 1})
	})
	t.Run("harvest", func(t *testing.T) {
		g := &explorerGame{actors: []any{explorerTestActor("BP_SmallMeteOre_C", "ore", "ore", 8, 0)}, quests: []any{explorerTestQuest("Gather", "Collect Titanium Ore", 0)}, items: []float64{1, 18}}
		g.hook = func(name string, _ map[string]any) (any, bool) {
			if name == "hotbar_use" {
				return map[string]any{}, true
			}
			return nil, false
		}
		e := explorerHarness(t, g)
		e.config.OSInput = false
		e.config.HarvestSeconds = 3
		e.nearby = []explorerActor{{Class: "BP_SmallMeteOre_C", Name: "ore", Kind: "ore", Loc: explorerPoint{X: 8}}}
		_ = e.runRoutine(explorerTestContext(t), "harvest_nearest_ore", map[string]any{"name": "ore"}, "operator")
		check(t, g, map[string]int{"hotbar_use": 1, "input_action": 1})
	})
	t.Run("recover_from_death", func(t *testing.T) {
		g := explorerHubGame(&explorerHubWorld{dead: true, deathLoc: explorerPoint{X: 1}, cause: "hydration"})
		e := explorerHarness(t, g)
		e.config.OSInput = false
		if r := e.runRoutine(explorerTestContext(t), "recover_from_death", nil, "operator"); !r.OK {
			t.Fatal(r)
		}
		check(t, g, map[string]int{"input_action": 3, "ui_take_all": 1, "ui_close": 1})
	})
	t.Run("disabled_tool", func(t *testing.T) {
		g := &explorerGame{}
		g.hook = func(name string, _ map[string]any) (any, bool) {
			if name == "input_action" {
				return explorerFakeError("tool disabled"), true
			}
			return nil, false
		}
		e := explorerHarness(t, g)
		e.config.OSInput = false
		if err := e.pressKey(explorerTestContext(t), "e"); err == nil || err.Error() != "in-game input unavailable: input_action" {
			t.Fatalf("error: %v", err)
		}
		check(t, g, map[string]int{"input_action": 1})
	})
	t.Run("harvester_fallback", func(t *testing.T) {
		g := &explorerGame{}
		e := explorerHarness(t, g)
		e.config.OSInput = false
		if err := e.pressKey(explorerTestContext(t), "1"); err != nil {
			t.Fatal(err)
		}
		check(t, g, map[string]int{"hotbar_use": 1, "input_action": 1})
		if action := g.calls("input_action")[0]["action"]; action != "EquipNextWeapon" {
			t.Fatalf("action=%v", action)
		}
	})
}

func TestExplorerEatNoInventoryFood(t *testing.T) {
	g := &explorerGame{}
	g.hook = func(name string, _ map[string]any) (any, bool) {
		if name == "hotbar_assign" {
			return explorerFakeError("matching consumable not found in local inventory"), true
		}
		return nil, false
	}
	e := explorerHarness(t, g)
	if r := e.runRoutine(explorerTestContext(t), "eat", nil, "operator"); r.OK || r.Reason != explorerNoFood {
		t.Fatalf("eat %+v", r)
	}
	if len(g.calls("hotbar_assign")) != 7 || g.sequence("key") != "" {
		t.Fatalf("calls %s", g.sequence("hotbar_assign", "key"))
	}
}

func TestSurvivalNotesMissingFoodOnce(t *testing.T) {
	g := &explorerGame{hydration: []float64{10}}
	g.hook = func(name string, _ map[string]any) (any, bool) {
		if name == "hotbar_assign" {
			return explorerFakeError("matching consumable not found in local inventory"), true
		}
		return nil, false
	}
	e := explorerHarness(t, g)
	for range 2 {
		if _, err := e.observe(explorerTestContext(t)); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Count(explorerNotes(t, e), "no food; need foraging"); got != 1 {
		t.Fatalf("notes %s", explorerNotes(t, e))
	}
	if g.sequence("key") != "" {
		t.Fatalf("unexpected key %s", g.sequence("key"))
	}
}

func TestLootContainerTakesAllAndCloses(t *testing.T) {
	g := &explorerGame{x: 2, actors: []any{explorerTestActor("BP_DeathDropItem_Scientist_C", "corpse", "interactable", 0, 0)}}
	reads := 0
	g.hook = func(name string, _ map[string]any) (any, bool) {
		if name == "death_site" {
			reads++
			return map[string]any{"drops": []any{}}, true
		}
		return nil, false
	}
	e := explorerHarness(t, g)
	r := e.runRoutine(explorerTestContext(t), "loot_container", map[string]any{"class": "BP_DeathDropItem"}, "operator")
	if !r.OK || r.Reason != "drop disappeared" || reads != 1 {
		t.Fatalf("loot %+v reads=%d", r, reads)
	}
	if got := g.sequence("move_to", "look_at", "key", "pause"); !strings.Contains(got, "look_at,key e/150,pause 1s,key f/150,pause 700ms,key q/150") {
		t.Fatalf("sequence %s", got)
	}
}

func TestDeathInsideLanderLootsBeforeExit(t *testing.T) {
	w := &explorerHubWorld{dead: true, deathLoc: explorerPoint{X: 1}, cause: "hydration"}
	g := explorerHubGame(w)
	e := explorerHarness(t, g)
	r := e.runRoutine(explorerTestContext(t), "recover_from_death", nil, "operator")
	if !r.OK || r.Reason != "recovered" {
		t.Fatalf("recover %+v", r)
	}
	if len(g.calls("respawn")) != 1 || len(g.calls("death_site")) != 2 || len(g.calls("move")) != 1 || !e.landerExited {
		t.Fatalf("sequence %s", g.sequence("respawn", "death_site", "move", "key"))
	}
	seq := g.sequence("respawn", "death_site", "look_at", "move")
	if strings.Index(seq, "death_site") > strings.Index(seq, "look_at") {
		t.Fatalf("looted after exit: %s", seq)
	}
	if !strings.Contains(g.sequence("key"), "key e/150,key f/150,key q/150") {
		t.Fatalf("keys %s", g.sequence("key"))
	}
}

func TestGetFoodTriesBothStorages(t *testing.T) {
	g := &explorerGame{x: 1, actors: []any{
		explorerTestActor("CrBuildingActorBase", "BP_Hub_C_1", "building", 0, 0),
		explorerTestActor(explorerStorageClass, "storage-1", "building", 2, 0),
		explorerTestActor(explorerStorageClass, "storage-2", "building", -2, 0),
	}}
	g.hook = func(name string, _ map[string]any) (any, bool) {
		if name == "hotbar_assign" {
			return explorerFakeError("matching consumable not found in local inventory"), true
		}
		return nil, false
	}
	e := explorerHarness(t, g)
	if r := e.runRoutine(explorerTestContext(t), "get_food", nil, "operator"); r.OK || r.Reason != explorerNoFood {
		t.Fatalf("food %+v", r)
	}
	if got := g.sequence("key"); got != "key e/150,key f/150,key q/150,key e/150,key f/150,key q/150" {
		t.Fatalf("keys %s", got)
	}
}
