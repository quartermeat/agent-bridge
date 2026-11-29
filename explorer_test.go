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
	"sync"
	"testing"
	"time"
)

// explorerGame is a fake game behind the mailbox. Like the mod, it reports
// player_state and nearby locations in centimetres and action results in metres.
type explorerGame struct {
	mu        sync.Mutex
	log       []string // tool calls and inputs, in order
	args      map[string][]map[string]any
	x, y      float64 // player, metres
	hydration []float64
	actors    []any
	stuck     bool
	moveReply any
	items     []float64
	quests    []any
}

func explorerShift(values *[]float64, fallback float64) float64 {
	if len(*values) == 0 {
		return fallback
	}
	v := (*values)[0]
	if len(*values) > 1 {
		*values = (*values)[1:]
	}
	return v
}

func (g *explorerGame) respond(name string, raw json.RawMessage) any {
	g.mu.Lock()
	defer g.mu.Unlock()
	var args map[string]any
	_ = json.Unmarshal(raw, &args)
	g.log = append(g.log, name)
	g.args[name] = append(g.args[name], args)
	switch name {
	case "player_state":
		h := explorerShift(&g.hydration, 100)
		return map[string]any{"loc": map[string]any{"x": g.x * 100, "y": g.y * 100, "z": 0}, "attributes": map[string]any{
			"Hydration": map[string]any{"CurrentHydration": map[string]any{"current": h}, "MaxHydration": map[string]any{"current": 100}},
		}}
	case "nearby":
		return map[string]any{"actors": append([]any{}, g.actors...)}
	case "move_to":
		if g.moveReply != nil {
			return g.moveReply
		}
		if g.stuck {
			return map[string]any{"stuck": true, "reached": false, "loc": map[string]any{"x": g.x, "y": g.y, "z": 0}}
		}
		g.x, g.y = args["x"].(float64), args["y"].(float64)
		return map[string]any{"reached": true, "loc": map[string]any{"x": g.x, "y": g.y, "z": 0}}
	case "inventory":
		return map[string]any{"items": []any{map[string]any{"name": "unresolved item", "count": explorerShift(&g.items, 1)}}}
	case "quests":
		return map[string]any{"objectives": append([]any{}, g.quests...)}
	}
	return map[string]any{}
}

func (g *explorerGame) calls(name string) []map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.args[name])
}

// sequence returns the log with only the named entries kept.
func (g *explorerGame) sequence(keep ...string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for _, entry := range g.log {
		name, _, _ := strings.Cut(entry, " ")
		if slices.Contains(keep, name) {
			out = append(out, entry)
		}
	}
	return strings.Join(out, ",")
}

// explorerHarness wires an explorer to a fake game, with no real input or waits.
func explorerHarness(t *testing.T, g *explorerGame) *explorer {
	t.Helper()
	mailbox, state := t.TempDir(), t.TempDir()
	g.args = map[string][]map[string]any{}
	t.Cleanup(explorerFakeMailbox(t, mailbox, g.respond))
	cfg := explorerConfig{Mailbox: mailbox, StateDir: state, Notes: filepath.Join(state, "notes.md"), CellM: 40, RadiusM: 40, FoodKey: "4", HarvestSeconds: 30}
	e := newExplorer(cfg, func(string, ...any) {})
	e.jitter = nil
	e.pause = func(ctx context.Context, d time.Duration) error {
		g.mu.Lock()
		g.log = append(g.log, "pause "+d.String())
		g.mu.Unlock()
		return ctx.Err()
	}
	e.input = func(_ context.Context, name string, args map[string]any) error {
		g.mu.Lock()
		defer g.mu.Unlock()
		what := args["key"]
		if name == "click" {
			what = args["button"]
		}
		g.log = append(g.log, fmt.Sprintf("%s %v/%v", name, what, args["hold_ms"]))
		return nil
	}
	e.ask = func(context.Context, string) map[string]any {
		t.Error("unexpected cloud call")
		return crewmateToolText("unexpected", true)
	}
	e.model = func(context.Context, string, string) (string, TokenUsage, error) {
		t.Error("unexpected model call")
		return "", TokenUsage{}, errors.New("unexpected")
	}
	e.grid = newExplorerGrid(explorerPoint{}, 40, 40)
	if err := os.MkdirAll(filepath.Join(state, "explorer"), 0700); err != nil {
		t.Fatal(err)
	}
	return e
}

func explorerTestContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func explorerNotes(t *testing.T, e *explorer) string {
	t.Helper()
	b, err := os.ReadFile(e.config.Notes)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

// explorerTestActor takes metres and builds a mod-shaped (centimetre) row.
func explorerTestActor(class, name, kind string, x, y float64) any {
	return map[string]any{"class": class, "name": name, "kind": kind, "loc": map[string]any{"x": x * 100, "y": y * 100, "z": 150}}
}

func explorerTestQuest(title, task string, current float64) any {
	return map[string]any{"title": title, "state": "Active", "done": false, "tasks": []any{
		map[string]any{"title": task, "current": current, "target": 12, "done": false}}}
}

func TestExplorerFrontier(t *testing.T) {
	g := newExplorerGrid(explorerPoint{X: 100, Y: 200}, 40, 80)
	if len(g.Cells) != 13 {
		t.Fatalf("cells=%d", len(g.Cells))
	}
	if got := g.frontier(explorerPoint{X: 100, Y: 200}, nil)[0]; got.X != 0 || got.Y != 0 {
		t.Fatalf("first cell=%+v", got)
	}
	g.Cells["0,0"].Visited = true
	g.Cells["1,0"].Blocked = true
	open := g.frontier(explorerPoint{X: 142, Y: 200}, nil)
	if len(open) != 11 || open[0] == g.Cells["0,0"] || open[0] == g.Cells["1,0"] {
		t.Fatalf("selected unavailable cell=%+v of %d", open[0], len(open))
	}
	// Jitter of at most a quarter cell never beats a clearly nearer cell.
	near := g.frontier(explorerPoint{X: 100, Y: 280}, func() float64 { return 0.99 })[0]
	if near.X != 0 || near.Y != 2 {
		t.Fatalf("jittered cell=%+v", near)
	}
}

func TestExplorerStuckDetourBlockedDedupeAndResume(t *testing.T) {
	g := &explorerGame{stuck: true, actors: []any{explorerTestActor("Rock_C", "rock-1", "building", 500, 0)}}
	e := explorerHarness(t, g)
	if err := e.run(explorerTestContext(t)); err != nil {
		t.Fatal(err)
	}
	moves := g.calls("move_to")
	if len(moves) != 10 {
		t.Fatalf("moves=%d, want a target and a detour for each of five cells", len(moves))
	}
	// The first cell is home itself, so the detour is exactly one cell sideways.
	if math.Abs(math.Hypot(moves[1]["x"].(float64), moves[1]["y"].(float64))-40) > 0.01 || moves[0]["sprint"] != true {
		t.Fatalf("detour=%v", moves[1])
	}
	for _, c := range e.grid.Cells {
		if !c.Blocked || c.Visited {
			t.Fatalf("unblocked cell %+v", c)
		}
	}
	mapData, err := os.ReadFile(e.mapPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(mapData), "rock-1") != 1 || !strings.Contains(string(mapData), `"x":500`) {
		t.Fatalf("map dedupe or units failed: %s", mapData)
	}
	notes := explorerNotes(t, e)
	if strings.Count(notes, "[discovery]") != 1 || strings.Count(notes, "[actions-needed]") != 1 || !strings.Contains(notes, "blocked cell=5; stuck=10") {
		t.Fatalf("notes=%s", notes)
	}
	// A second run resumes the grid and map: nothing is left to explore.
	again := newExplorer(e.config, func(string, ...any) {})
	if err := again.run(explorerTestContext(t)); err != nil {
		t.Fatal(err)
	}
	if len(g.calls("move_to")) != 10 || !again.seenNames["rock-1"] || !again.seenClasses["Rock_C"] || strings.Count(explorerNotes(t, e), "[discovery]") != 1 {
		t.Fatal("resume repeated work")
	}
}

func TestExplorerDetourThenSuccessVisits(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	n := 0
	e.call = func(context.Context, string, json.RawMessage, time.Duration) map[string]any {
		n++
		if n == 1 {
			return crewmateToolText(`{"reached":false,"distance_left_m":20,"loc":{"x":10,"y":0,"z":-6}}`, false)
		}
		return crewmateToolText(`{"reached":true,"loc":{"x":40,"y":0,"z":0}}`, false)
	}
	cell := e.grid.Cells["1,0"]
	reached, err := e.travel(context.Background(), explorerPoint{}, explorerLeg{cell: cell, target: e.grid.point(cell)})
	if err != nil || !reached || n != 3 || e.stuckRun != 0 || e.actions["cliff or drop"] != 1 {
		t.Fatalf("reached=%v err=%v calls=%d run=%d gaps=%s", reached, err, n, e.stuckRun, e.gaps())
	}
}

func TestExplorerUnavailableOrCancelledMoveDoesNotBlock(t *testing.T) {
	for name, wait := range map[string]time.Duration{"cancelled": explorerYield, "bad": explorerRetry} {
		t.Run(name, func(t *testing.T) {
			g := &explorerGame{moveReply: map[string]any{"cancelled": true}}
			if name == "bad" {
				g.moveReply = "not an object"
			}
			e := explorerHarness(t, g)
			ctx, cancel := context.WithCancel(explorerTestContext(t))
			var waited time.Duration
			e.pause = func(_ context.Context, d time.Duration) error { waited = d; cancel(); return context.Canceled }
			if err := e.run(ctx); err != nil {
				t.Fatal(err)
			}
			if waited != wait {
				t.Fatalf("waited=%v", waited)
			}
			for _, c := range e.grid.Cells {
				if c.Blocked || c.Visited {
					t.Fatalf("grid changed: %+v", c)
				}
			}
		})
	}
}

func TestExplorerSurvivalReflexAndEatRoutine(t *testing.T) {
	// Low at first, restored after one press.
	g := &explorerGame{hydration: []float64{20, 70}}
	e := explorerHarness(t, g)
	if _, err := e.observe(explorerTestContext(t)); err != nil {
		t.Fatal(err)
	}
	if got := g.sequence("key", "pause"); got != "key 4/150,pause 2s" {
		t.Fatalf("eat=%s", got)
	}
	if e.hydration != 0.7 || strings.Contains(explorerNotes(t, e), "Food key") {
		t.Fatalf("hydration=%v notes=%s", e.hydration, explorerNotes(t, e))
	}
	// Food that does nothing is noted once per episode.
	g = &explorerGame{hydration: []float64{20}}
	e = explorerHarness(t, g)
	for range 2 {
		if _, err := e.observe(explorerTestContext(t)); err != nil {
			t.Fatal(err)
		}
	}
	if e.actions["food did not restore vitals"] != 2 || strings.Count(explorerNotes(t, e), "did not restore Hydration") != 1 {
		t.Fatalf("gaps=%s notes=%s", e.gaps(), explorerNotes(t, e))
	}
	// No reflex at 30% or above.
	g = &explorerGame{hydration: []float64{30}}
	e = explorerHarness(t, g)
	if _, err := e.observe(explorerTestContext(t)); err != nil {
		t.Fatal(err)
	}
	if got := g.sequence("key"); got != "" {
		t.Fatalf("unexpected keys=%s", got)
	}
}

func TestExplorerHarvestNearestOreRoutine(t *testing.T) {
	g := &explorerGame{
		actors: []any{
			explorerTestActor("BP_TipMeteOre_C", "far-ore", "ore", 20, 0),
			explorerTestActor("BP_SmallMeteOre_C", "near-ore", "ore", 8, 0),
		},
		quests: []any{explorerTestQuest("Gather", "Find and collect Titanium Ore", 0)},
		items:  []float64{1, 18},
	}
	e := explorerHarness(t, g)
	e.config.HarvestSeconds = 15
	if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
		t.Fatal(err)
	}
	moves, looks := g.calls("move_to"), g.calls("look_at")
	if len(moves) != 1 || moves[0]["x"] != 8.0 || moves[0]["stop_m"] != 3.0 || len(looks) != 1 || looks[0]["z"] != 1.5 {
		t.Fatalf("moves=%v looks=%v", moves, looks)
	}
	// 15 s: two bursts, a vent, then what is left of the budget.
	want := "move_to,look_at,key 1/150,pause 1s,click 1/3000,click 1/3000,pause 5s,click 1/3000,click 1/1000"
	if got := g.sequence("move_to", "look_at", "key", "click", "pause"); got != want {
		t.Fatalf("sequence=%s", got) // 3+3+5+3 = 14 s leaves a final 1 s burst
	}
	if len(g.calls("inventory")) != 2 || !strings.Contains(explorerNotes(t, e), "[progress] explorer harvested BP_SmallMeteOre_C") || !strings.Contains(explorerNotes(t, e), "inventory +17") {
		t.Fatalf("recheck missing: %s", explorerNotes(t, e))
	}
	if !e.tried["near-ore"] || e.tried["far-ore"] {
		t.Fatalf("tried=%v", e.tried)
	}
}

func TestExplorerHarvestOnlyWhenNeededAndReportsNothing(t *testing.T) {
	ore := explorerTestActor("BP_TipMeteOre_C", "ore", "ore", 8, 0)
	g := &explorerGame{actors: []any{ore}, quests: []any{explorerTestQuest("Build Base Core", "Place the Base Core, then explore more", 0)}}
	e := explorerHarness(t, g)
	if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
		t.Fatal(err)
	}
	if len(g.calls("move_to")) != 0 || g.sequence("click", "key") != "" {
		t.Fatal("harvested without a quest that needs ore")
	}
	// Ore the player does not pass is left alone.
	g = &explorerGame{actors: []any{explorerTestActor("BP_TipMeteOre_C", "ore", "ore", 40, 0)}, quests: []any{explorerTestQuest("Collect Meteorite Heart", "Mine it", 0)}}
	e = explorerHarness(t, g)
	if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
		t.Fatal(err)
	}
	if len(g.calls("move_to")) != 0 {
		t.Fatal("went out of the way for ore")
	}
	g = &explorerGame{actors: []any{ore}, quests: []any{explorerTestQuest("Collect Meteorite Heart", "Use the Harvester", 0)}}
	e = explorerHarness(t, g)
	e.config.HarvestSeconds = 3
	for range 2 {
		if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
			t.Fatal(err)
		}
	}
	if got := g.sequence("click"); got != "click 1/3000" || e.actions["harvest_nearest_ore gave nothing"] != 1 {
		t.Fatalf("clicks=%s gaps=%s", got, e.gaps())
	}
}

func TestExplorerGatherPlantRoutine(t *testing.T) {
	actors := []any{
		explorerTestActor("BP_PowerPlant_C", "plant-building", "building", 2, 0),
		explorerTestActor("BP_Hydrobulb_C", "Map.Level:bulb-1", "interactable", 30, 0),
	}
	g := &explorerGame{actors: actors, hydration: []float64{50}, items: []float64{1, 2}}
	e := explorerHarness(t, g)
	p, err := e.stop(explorerTestContext(t), explorerPoint{})
	if err != nil {
		t.Fatal(err)
	}
	moves := g.calls("move_to")
	if len(moves) != 1 || moves[0]["x"] != 30.0 || p.X != 30 {
		t.Fatalf("moves=%v position=%+v", moves, p)
	}
	if got := g.sequence("move_to", "key"); got != "move_to,key e/150" {
		t.Fatalf("sequence=%s", got)
	}
	if e.actions["gather_plant gave nothing"] != 0 || e.actions["unknown interactable"] != 0 {
		t.Fatalf("gaps=%s", e.gaps())
	}
	// 60% hydration is not thirsty.
	g = &explorerGame{actors: actors, hydration: []float64{60}}
	e = explorerHarness(t, g)
	if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
		t.Fatal(err)
	}
	if len(g.calls("move_to")) != 0 || g.sequence("key") != "" {
		t.Fatal("gathered while hydrated")
	}
}

func TestExplorerLocalModelChoiceAndFallback(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	e.config.LocalModel = "fake"
	frontier := e.grid.frontier(explorerPoint{}, nil)
	// Nothing unusual: no model call (the harness fails the test on one).
	if leg := e.nextLeg(context.Background(), explorerPoint{}, frontier); leg.cell != frontier[0] {
		t.Fatalf("leg=%+v", leg)
	}
	var logs []string
	e.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	for _, tc := range []struct {
		answer string
		err    error
		want   int
	}{{"2", nil, 1}, {" 3\n", nil, 2}, {"2 extra", nil, 0}, {"9", nil, 0}, {"0", nil, 0}, {"", nil, 0}, {"2", errors.New("SECRET detail"), 0}} {
		prompt := ""
		e.model = func(_ context.Context, _, p string) (string, TokenUsage, error) {
			prompt = p
			return tc.answer, TokenUsage{Input: 11, Output: 2}, tc.err
		}
		e.stuckRun = 2
		if leg := e.nextLeg(context.Background(), explorerPoint{}, frontier); leg.cell != frontier[tc.want] || leg.target != e.grid.point(frontier[tc.want]) {
			t.Fatalf("answer %q: leg=%+v", tc.answer, leg)
		}
		if !strings.Contains(prompt, "1. ") || !strings.Contains(prompt, "4. return home") || strings.Contains(prompt, "5. ") {
			t.Fatalf("prompt=%s", prompt)
		}
	}
	// A new object adds an option that is not a grid cell.
	e.model = func(context.Context, string, string) (string, TokenUsage, error) { return "5", TokenUsage{}, nil }
	e.newObject = &explorerActor{Class: "Thing_C", Kind: "interactable", Loc: explorerPoint{X: 7}}
	if leg := e.nextLeg(context.Background(), explorerPoint{}, frontier); leg.cell != nil || leg.target.X != 7 {
		t.Fatalf("approach leg=%+v", leg)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "tokens input=11 output=2") || strings.Contains(joined, "SECRET") {
		t.Fatalf("logs=%s", joined)
	}
}

func TestExplorerCrewmateRateLimit(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	count := 0
	e.ask = func(context.Context, string) map[string]any {
		count++
		return crewmateToolText("Try the\nridge", false)
	}
	e.guidance(context.Background()) // off by default
	e.config.CrewmateEvery = time.Hour
	e.guidance(context.Background())
	e.guidance(context.Background())
	if count != 1 || !strings.Contains(explorerNotes(t, e), "[guidance] Try the ridge\n") {
		t.Fatalf("guidance calls=%d notes=%s", count, explorerNotes(t, e))
	}
	e.lastCrewmate = time.Now().Add(-2 * time.Hour)
	e.guidance(context.Background())
	if count != 2 {
		t.Fatalf("guidance calls=%d", count)
	}
}

func TestExplorerProgressRateLimit(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	e.progress()
	e.progress()
	b, err := os.ReadFile(filepath.Join(e.config.Mailbox, "reply.jsonl"))
	if err != nil || strings.Count(string(b), "\n") != 1 || !strings.Contains(string(b), `"kind":"captain"`) || !strings.Contains(string(b), "explorer: cell 0/5, 0 new actors") {
		t.Fatalf("reply=%s err=%v", b, err)
	}
}

func TestExplorerMapNeverRotates(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	old := strings.Repeat("x", crewmateMaxLine+1) + "\n"
	if err := os.WriteFile(e.mapPath(), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.recordActors([]explorerActor{{Name: "a", Class: "A_C"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(e.mapPath())
	if err != nil || !strings.HasPrefix(string(b), old) || len(b) <= len(old) {
		t.Fatalf("map was truncated: len=%d err=%v", len(b), err)
	}
}

func TestExplorerStopFile(t *testing.T) {
	mailbox := t.TempDir()
	if err := os.WriteFile(filepath.Join(mailbox, "captain.stop"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	e := newExplorer(explorerConfig{Mailbox: mailbox, StateDir: t.TempDir(), CellM: 40, RadiusM: 40}, func(string, ...any) {})
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mailbox, "req.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stopped explorer sent requests")
	}
}

func TestExplorerStopFileDuringMoveStopsGame(t *testing.T) {
	g := &explorerGame{}
	e := explorerHarness(t, g)
	call := e.call
	e.call = func(ctx context.Context, name string, args json.RawMessage, timeout time.Duration) map[string]any {
		if name != "move_to" {
			return call(ctx, name, args, timeout)
		}
		if err := os.WriteFile(filepath.Join(e.config.Mailbox, "captain.stop"), nil, 0600); err != nil {
			t.Error(err)
		}
		<-ctx.Done() // a deferred action response that never arrives
		return crewmateToolText("game did not respond", true)
	}
	if err := e.run(explorerTestContext(t)); err != nil {
		t.Fatal(err)
	}
	if len(g.calls("stop")) != 1 || !strings.Contains(explorerNotes(t, e), "[actions-needed]") {
		t.Fatal("in-game movement not stopped or summary missing")
	}
}

func TestExplorerArgs(t *testing.T) {
	cfg, err := explorerArgs([]string{"--state-dir", "/s", "--home", "-3225, -499", "--crewmate-every", "15m"})
	if err != nil || cfg.Home == nil || cfg.Home.X != -3225 || cfg.CellM != 40 || cfg.RadiusM != 400 || cfg.FoodKey != "4" || cfg.CrewmateEvery != 15*time.Minute || cfg.Notes != "/s/captain/notes.md" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
	if cfg, err = explorerArgs([]string{"--state-dir", "/s"}); err != nil || cfg.CrewmateEvery != 0 {
		t.Fatalf("guidance not off by default: %v %v", cfg.CrewmateEvery, err)
	}
	for _, bad := range [][]string{{"--cell-m", "0"}, {"--radius-m", "NaN"}, {"--food-key", "nope"}, {"--home", "1"}, {"--harvest-seconds", "-1"}, {"extra"}} {
		if _, err := explorerArgs(bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	// Covers `explorer --help` through the real dispatch.
	if err := run([]string{"explorer", "--help"}); err != nil {
		t.Fatal(err)
	}
}

func explorerFakeMailbox(t *testing.T, mailbox string, respond func(string, json.RawMessage) any) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		tail := &jsonlTail{path: filepath.Join(mailbox, "req.jsonl")}
		tail.started = true
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			lines, err := tail.poll()
			if err != nil {
				continue
			}
			for _, line := range lines {
				var req struct {
					ID   string          `json:"id"`
					Tool string          `json:"tool"`
					Args json.RawMessage `json:"args"`
				}
				if json.Unmarshal(line, &req) != nil || req.ID == "" {
					continue
				}
				_ = crewmateAppend(filepath.Join(mailbox, "resp.jsonl"), map[string]any{"v": 1, "id": req.ID, "ok": true, "result": respond(req.Tool, req.Args)})
			}
		}
	}()
	return func() { cancel(); <-done }
}
