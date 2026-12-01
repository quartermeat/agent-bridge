package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExplorerObjectiveCounters(t *testing.T) {
	raw, _ := json.Marshal([]any{map[string]any{"title": "Create Basic Building Materials", "tasks": []any{
		map[string]any{"text": "Find <highlight>Titanium Ore</> <highlight>[3/12]</>"},
		map[string]any{"text": "Find Wolfram Ore [12/12]"},
	}}})
	o, err := explorerParseObjective(map[string]json.RawMessage{"objectives": raw})
	if err != nil || o == nil || len(o.Tasks) != 2 || o.Tasks[0].Text != "Find Titanium Ore [3/12]" || o.Tasks[0].Cur != 3 || o.Tasks[0].Target != 12 || o.Tasks[0].Done || !o.Tasks[1].Done {
		t.Fatalf("objective=%+v err=%v", o, err)
	}
}

func TestMaterialsQuestMiningAndPrinter(t *testing.T) {
	titanium, wolfram := 0, 0
	g := &explorerGame{actors: []any{
		explorerTestActor("BP_TitaniumMeteOreChunk_C", "ti", "ore", 5, 0),
		explorerTestActor("BP_WolframMeteOreChunk_C", "wo", "ore", 10, 0),
		explorerTestActor("BP_Airlock_StartingHUB_C", "door", "door", 20, 0),
	}}
	g.hook = func(name string, _ map[string]any) (any, bool) {
		switch name {
		case "objectives":
			return map[string]any{"objectives": []any{map[string]any{"title": "Create Basic Building Materials", "tasks": []any{
				map[string]any{"text": fmt.Sprintf("Titanium Ore [%d/12]", titanium)},
				map[string]any{"text": fmt.Sprintf("Wolfram Ore [%d/12]", wolfram)},
			}}}}, true
		case "printer_state":
			return map[string]any{"printer_valid": true, "loc_m": map[string]any{"x": 30, "y": 0, "z": 0}}, true
		}
		return nil, false
	}
	e := explorerHarness(t, g)
	e.config.InputDisplay, e.config.KeyHoldMS = ":2", 700
	e.config.HarvestSeconds = 12
	e.screenshot = func(context.Context) ([]byte, error) { return []byte("png"), nil }
	input := e.input
	e.input = func(ctx context.Context, name string, args map[string]any) error {
		if name == "click" {
			g.mu.Lock()
			if titanium < 12 {
				titanium = 12
				g.actors = g.actors[1:]
			} else {
				wolfram = 12
				g.actors = g.actors[1:]
			}
			g.mu.Unlock()
		}
		return input(ctx, name, args)
	}
	r := e.materialsQuest(explorerTestContext(t))
	if !r.OK || titanium != 12 || wolfram != 12 {
		t.Fatalf("result=%+v counts=%d/%d", r, titanium, wolfram)
	}
	looks := g.calls("look_at")
	if len(looks) < 4 || looks[1]["x"] != float64(5) || looks[1]["z"] != float64(2) || looks[3]["x"] != float64(10) || looks[3]["z"] != float64(2) {
		t.Fatalf("looks=%v", looks)
	}
	keys := g.sequence("key")
	if !strings.Contains(keys, "key e/700,key e/700,key e/700") {
		t.Fatalf("keys=%s", keys)
	}
	if b, err := os.ReadFile(filepath.Join(e.config.StateDir, "explorer", "printer-ui.png")); err != nil || string(b) != "png" {
		t.Fatalf("image=%q err=%v", b, err)
	}
	if !strings.Contains(explorerNotes(t, e), "printer UI recipe needed") {
		t.Fatal("missing UI note")
	}
}

func explorerTestObjectives(title string) map[string]any {
	return map[string]any{"objectives": []any{map[string]any{"title": title, "tasks": []any{map[string]any{"text": "Obtain it"}}}}, "source": "hud", "errors": []any{}}
}

// explorerQuestGame shows whatever *title currently holds.
func explorerQuestGame(title *string, actors ...any) *explorerGame {
	g := &explorerGame{actors: actors}
	g.hook = func(name string, _ map[string]any) (any, bool) {
		if name == "objectives" {
			return explorerTestObjectives(*title), true
		}
		return nil, false
	}
	return g
}

func TestExplorerQuestChangeNoteAndStatus(t *testing.T) {
	title := "Collect Meteorite Heart"
	e := explorerHarness(t, explorerQuestGame(&title))
	ctx := explorerTestContext(t)
	for _, next := range []string{title, title, "Build Base Core", "Build Base Core"} {
		title = next
		if _, err := e.observe(ctx); err != nil {
			t.Fatal(err)
		}
	}
	notes := explorerNotes(t, e)
	if strings.Count(notes, "quest changed") != 1 || !strings.Contains(notes, "[progress] quest changed: Collect Meteorite Heart -> Build Base Core") {
		t.Fatalf("notes=%s", notes)
	}
	status := e.controlRequest(ctx, "status", "", nil, "", "", "", nil, 0, 0)
	o, _ := status["currentObjective"].(*explorerObjective)
	if o == nil || o.Title != "Build Base Core" || len(o.Tasks) != 1 || o.Tasks[0].Text != "Obtain it" {
		t.Fatalf("status=%v", status)
	}
}

func TestPrivateDisplayMeteoriteRecipe(t *testing.T) {
	title := "Collect Meteorite Heart"
	g := explorerQuestGame(&title, explorerTestActor("BP_TipMeteOre_C", "tip", "ore", 8, 0))
	e := explorerHarness(t, g)
	e.config.InputDisplay = ":2"
	e.config.KeyHoldMS = 700
	e.config.HarvestSeconds = 60
	old := e.input
	clicks := 0
	e.input = func(ctx context.Context, name string, args map[string]any) error {
		if name == "click" {
			clicks++
			if clicks == 12 {
				g.mu.Lock()
				title = "Build Base Core"
				g.mu.Unlock()
			}
		}
		return old(ctx, name, args)
	}
	r := e.runRoutine(explorerTestContext(t), "mine_target", nil, "operator")
	if !r.OK || r.Reason != "objective changed" || clicks != 12 {
		t.Fatalf("result=%+v clicks=%d", r, clicks)
	}
	if got := g.sequence("key", "click", "pause"); !strings.HasPrefix(got, "key 1/700,click 1/3000,pause 1.5s,click 1/3000") {
		t.Fatal(got)
	}
	if got := g.calls("look_at"); len(got) != 1 || got[0]["z"] != 2.8 {
		t.Fatalf("look=%v", got)
	}
}

func TestPrivateDisplayPlaceBaseCore(t *testing.T) {
	title := "Build Base Core"
	g := explorerQuestGame(&title)
	e := explorerHarness(t, g)
	e.config.InputDisplay = ":2"
	e.config.KeyHoldMS, e.config.ClickHoldMS, e.config.PlaceHoldMS = 700, 500, 1200
	e.config.BaseCoreX, e.config.BaseCoreY = 440, 300
	old := e.input
	e.input = func(ctx context.Context, name string, args map[string]any) error {
		if name == "click_scaled" && (args["x"] != float64(440) || args["y"] != float64(300)) {
			t.Fatalf("tile=%v", args)
		}
		if name == "key" && args["key"] == "q" {
			g.mu.Lock()
			title = "Create Basic Building Materials"
			g.mu.Unlock()
		}
		return old(ctx, name, args)
	}
	r := e.runRoutine(explorerTestContext(t), "place_base_core", nil, "operator")
	if !r.OK || r.Reason != "objective changed" {
		t.Fatalf("result=%+v", r)
	}
	if got := g.sequence("key", "click_scaled", "move_scaled", "click"); got != "key b/700,click_scaled <nil>/500,move_scaled <nil>/<nil>,click 1/1200,key q/700" {
		t.Fatal(got)
	}
}

func TestExplorerMeteoritePolicy(t *testing.T) {
	title := "Collect Meteorite Heart"
	g := explorerQuestGame(&title,
		explorerTestActor("BP_SmallMeteOre_C", "small", "ore", 5, 0),
		explorerTestActor("BP_MediumMeteOre_C", "medium", "ore", 10, 0),
		explorerTestActor("BP_TipMeteOre_C", "tip-far", "ore", 200, 0),
		explorerTestActor("BP_TipMeteOre_C", "tip", "ore", 120, 0))
	e := explorerHarness(t, g)
	input := e.input
	clicks := 0
	e.input = func(ctx context.Context, name string, args map[string]any) error {
		if name == "click" {
			if clicks++; clicks == 3 {
				g.mu.Lock()
				title = "Build Base Core"
				g.mu.Unlock()
			}
		}
		return input(ctx, name, args)
	}
	// No quests tool entry mentions ore: the policy does not need one.
	if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
		t.Fatal(err)
	}
	moves, looks := g.calls("move_to"), g.calls("look_at")
	if len(moves) != 1 || moves[0]["x"] != 120.0 || moves[0]["stop_m"] != 3.0 || len(looks) != 1 || looks[0]["x"] != 120.0 {
		t.Fatalf("moves=%v looks=%v", moves, looks)
	}
	want := "move_to,look_at,key 1/150,pause 1s,click 1/3000,click 1/3000,pause 5s,click 1/3000"
	if got := g.sequence("move_to", "look_at", "key", "click", "pause"); got != want {
		t.Fatalf("sequence=%s", got)
	}
	search := false
	for _, a := range g.calls("nearby") {
		search = search || a["radius_m"] == 400.0 && a["filter"] == "MeteOre"
	}
	notes := explorerNotes(t, e)
	if !search || !strings.Contains(notes, "quest changed: Collect Meteorite Heart -> Build Base Core") || !strings.Contains(notes, "objective changed") || strings.Contains(notes, "[actions-needed]") {
		t.Fatalf("search=%v notes=%s", search, notes)
	}
}

func TestExplorerMineSucceedsWhenOreDisappears(t *testing.T) {
	title := "Collect Meteorite Heart"
	g := explorerQuestGame(&title, explorerTestActor("BP_TipMeteOre_C", "tip", "ore", 8, 0))
	e := explorerHarness(t, g)
	input := e.input
	e.input = func(ctx context.Context, name string, args map[string]any) error {
		if name == "click" {
			g.mu.Lock()
			g.actors = nil
			g.mu.Unlock()
		}
		return input(ctx, name, args)
	}
	r := e.runRoutine(explorerTestContext(t), "mine_target", map[string]any{"filter": "MeteOre", "prefer": []any{"TipMeteOre"}}, "operator")
	if !r.OK || r.Reason != "ore mined" || len(g.calls("quests")) != 0 || g.sequence("click") != "click 1/3000" {
		t.Fatalf("result=%+v clicks=%s", r, g.sequence("click"))
	}
}

func TestExplorerMeteoritePolicyGivesUpAfterThreeOres(t *testing.T) {
	title := "Collect Meteorite Heart"
	var actors []any
	for i, name := range []string{"a", "b", "c", "d"} {
		actors = append(actors, explorerTestActor("BP_TipMeteOre_C", name, "ore", float64(10+10*i), 0))
	}
	g := explorerQuestGame(&title, actors...)
	e := explorerHarness(t, g)
	e.config.HarvestSeconds = 3
	for range 3 {
		if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
			t.Fatal(err)
		}
	}
	notes := explorerNotes(t, e)
	if len(g.calls("look_at")) != 3 || e.tried["d"] || strings.Count(notes, "[actions-needed] Routine mine_target failed: "+explorerMineNoResult) != 1 {
		t.Fatalf("looks=%d notes=%s", len(g.calls("look_at")), notes)
	}
}

func TestExplorerQuestPolicyWaits(t *testing.T) {
	title := "Collect Meteorite Heart"
	g := explorerQuestGame(&title)
	e := explorerHarness(t, g)
	now := time.Unix(1000, 0)
	e.now = func() time.Time { return now }
	stop := func(want int) {
		t.Helper()
		if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
			t.Fatal(err)
		}
		if got := len(e.lastRoutines); got != want {
			t.Fatalf("routines=%d want %d", got, want)
		}
	}
	stop(1) // no ore is loaded
	stop(1)
	now = now.Add(explorerQuestRetry)
	stop(2)
	// Low vitals come first.
	now = now.Add(explorerQuestRetry)
	g.hydration = []float64{20}
	stop(3)
	if last := e.lastRoutines[2].Name; last != "eat" {
		t.Fatalf("ran %s with low vitals", last)
	}
}

func TestExplorerUnknownQuestNotedOnce(t *testing.T) {
	title := "Repair the Antenna"
	g := explorerQuestGame(&title)
	e := explorerHarness(t, g)
	if err := e.run(explorerTestContext(t)); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(explorerNotes(t, e), "[actions-needed] no policy for quest 'Repair the Antenna'"); got != 1 || len(g.calls("move_to")) == 0 {
		t.Fatalf("notes=%s", explorerNotes(t, e))
	}
}

func TestExplorerObjectivesUnavailableFallsBack(t *testing.T) {
	g := &explorerGame{
		actors: []any{explorerTestActor("BP_SmallMeteOre_C", "ore", "ore", 8, 0)},
		quests: []any{explorerTestQuest("Gather", "Collect Titanium Ore", 0)},
	}
	g.hook = func(name string, _ map[string]any) (any, bool) {
		if name == "objectives" {
			return explorerFakeError("tool disabled"), true
		}
		return nil, false
	}
	e := explorerHarness(t, g)
	if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
		t.Fatal(err)
	}
	if e.objective != nil || len(e.lastRoutines) != 1 || e.lastRoutines[0].Name != "harvest_nearest_ore" || strings.Contains(explorerNotes(t, e), "no policy") {
		t.Fatalf("routines=%+v", e.lastRoutines)
	}
}

func TestWatchQuestStalled(t *testing.T) {
	var q crewmateQuest
	start := time.Unix(1000, 0)
	at := func(minutes int, title string, paused bool) bool {
		status := watchTestStatus(1, "autonomous", paused)
		status["currentObjective"] = map[string]any{"title": title}
		_, fired := q.observe(start.Add(time.Duration(minutes)*time.Minute), status)
		return fired
	}
	if at(0, "a", false) || at(19, "a", false) || !at(20, "a", false) {
		t.Fatal("stall boundary")
	}
	if at(21, "b", false) || at(40, "b", false) || !at(41, "b", false) {
		t.Fatal("new title did not restart the timer")
	}
	if at(42, "b", true) || at(43, "b", false) || at(62, "b", false) {
		t.Fatal("pause did not restart the timer")
	}
}

func TestObjectivesMCPTools(t *testing.T) {
	for _, angel := range []bool{false, true} {
		if !mailboxAllowedTool(crewmateMCPTools(angel), "objectives") {
			t.Fatal("crewmate lacks objectives")
		}
	}
}
