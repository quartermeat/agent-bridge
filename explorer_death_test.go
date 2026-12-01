package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// explorerHubWorld is a starting hub at the origin with its airlock 4 m east.
// The pawn only gets out if both doors are opened and it then walks forward.
type explorerHubWorld struct {
	dead      bool
	jammed    bool // walking forward goes nowhere
	deathLoc  explorerPoint
	cause     string
	siteReads int
}

func explorerHubGame(w *explorerHubWorld) *explorerGame {
	g := &explorerGame{x: 1, items: []float64{1, 3}}
	g.actors = []any{
		explorerTestActor("CrBuildingActorBase", "BP_Hub_C /Game/Map.Level:BP_Hub_C_1", "", 0, 0),
		explorerTestActor("CrBuildingActorBase", "BP_Airlock_StartingHUB_C /Game/Map.Level:BP_Airlock_StartingHUB_C_1", "", 4, 0),
		explorerTestActor("CrCustomDoor", "other-door", "", 1.5, 0),
	}
	g.hook = func(name string, args map[string]any) (any, bool) {
		switch name {
		case "player_state":
			if !w.dead {
				return nil, false
			}
			return map[string]any{"dead": true, "respawn_screen": true, "death": map[string]any{
				"t": 100, "loc": map[string]any{"x": w.deathLoc.X * 100, "y": w.deathLoc.Y * 100, "z": 0},
				"last_vitals": map[string]any{"health": "0/100", "hydration": "12/120"}, "likely_cause": w.cause,
				"nearest_enemy": map[string]any{"class": "BP_Bug_C", "distance_m": 3.5}}}, true
		case "respawn":
			w.dead, g.x, g.y = false, 1, 0
			return map[string]any{"respawned": true, "loc": map[string]any{"x": 1, "y": 0, "z": 0}}, true
		case "move_to":
			// Stage 2: the move outward from inside the chamber gets stuck.
			if args["x"] == 10.0 && args["stop_m"] == 0.5 {
				g.x = 5
				return map[string]any{"stuck": true, "reached": false, "loc": map[string]any{"x": 5, "y": 0, "z": 0}}, true
			}
		case "move":
			if !w.jammed {
				g.x = 24.9
			}
			return map[string]any{}, true
		case "death_site":
			w.siteReads++
			if w.siteReads > 1 {
				return map[string]any{"drops": []any{}}, true
			}
			drop := func(x, y float64) any {
				return map[string]any{"class": "BP_DeathDropItem_C", "name": "drop", "loc_m": map[string]any{"x": x, "y": y, "z": 1}}
			}
			return map[string]any{"drops": []any{drop(w.deathLoc.X+3, w.deathLoc.Y), drop(900, 900)}}, true
		}
		return nil, false
	}
	return g
}

func TestExplorerUnstuckDialogAndCooldown(t *testing.T) {
	g := &explorerGame{}
	e := explorerHarness(t, g)
	e.config.InputDisplay = ":2"
	now := time.Now()
	e.now = func() time.Time { return now }
	var inputs []string
	e.input = func(_ context.Context, name string, args map[string]any) error {
		inputs = append(inputs, name)
		if name == "key" && (args["key"] != "escape" || args["hold_ms"] != float64(700)) {
			t.Fatalf("key=%v", args)
		}
		if name == "click_scaled" {
			x, y := args["x"], args["y"]
			if len(inputs) == 2 && (x != float64(304) || y != float64(912)) || len(inputs) == 3 && (x != float64(853) || y != float64(882)) {
				t.Fatalf("click=%v", args)
			}
		}
		return nil
	}
	r := e.runRoutine(explorerTestContext(t), "unstuck", nil, "operator")
	if !r.OK || len(inputs) != 3 || len(g.calls("respawn")) != 1 {
		t.Fatalf("result=%+v inputs=%v respawns=%v", r, inputs, g.calls("respawn"))
	}
	if r = e.runRoutine(explorerTestContext(t), "unstuck", nil, "operator"); r.OK || len(inputs) != 3 {
		t.Fatalf("cooldown result=%+v inputs=%v", r, inputs)
	}
}

const explorerExitSequence = "look_at,move_to,key e/150,pause 3s,move_to,pause 1s,look_at,key e/150,pause 3s,look_at,move"

func TestExitLanderTwoStages(t *testing.T) {
	g := explorerHubGame(&explorerHubWorld{})
	e := explorerHarness(t, g)
	r := e.runRoutine(explorerTestContext(t), "exit_lander", nil, "operator")
	if !r.OK || r.Reason != "left lander" || !e.landerExited {
		t.Fatalf("result %+v", r)
	}
	if got := g.sequence("look_at", "move_to", "key", "pause", "move"); got != explorerExitSequence {
		t.Fatalf("sequence=%s", got)
	}
	moves, looks := g.calls("move_to"), g.calls("look_at")
	if moves[0]["x"] != 4.0 || moves[0]["stop_m"] != 0.5 || moves[1]["x"] != 10.0 || looks[1]["x"] != 10.0 || looks[2]["x"] != 10.0 {
		t.Fatalf("moves=%v looks=%v", moves, looks)
	}
	if walk := g.calls("move")[0]; walk["direction"] != "forward" || walk["seconds"] != 5.0 {
		t.Fatalf("walk=%v", walk)
	}
	// Running it again outside does nothing.
	if r = e.runRoutine(explorerTestContext(t), "exit_lander", nil, "operator"); !r.OK || r.Reason != "already outside" || len(g.calls("move")) != 1 {
		t.Fatalf("second run %+v", r)
	}
}

func TestExitLanderQuestChangeConfirms(t *testing.T) {
	g := explorerHubGame(&explorerHubWorld{jammed: true})
	inner, quests := g.hook, 0
	g.hook = func(name string, args map[string]any) (any, bool) {
		if name == "quests" {
			quests++
			return map[string]any{"objectives": []any{explorerTestQuest("Leave", "Go outside", float64(quests))}}, true
		}
		return inner(name, args)
	}
	e := explorerHarness(t, g)
	if r := e.runRoutine(explorerTestContext(t), "exit_lander", nil, "operator"); !r.OK || r.Reason != "quest changed" {
		t.Fatalf("result %+v", r)
	}
}

func TestExitLanderStuckPausesAfterThree(t *testing.T) {
	g := explorerHubGame(&explorerHubWorld{jammed: true})
	e := explorerHarness(t, g)
	ctx, cancel := context.WithCancel(explorerTestContext(t))
	defer cancel()
	e.pause = func(ctx context.Context, _ time.Duration) error {
		if !e.control.autonomous() {
			cancel()
		}
		return ctx.Err()
	}
	if err := e.run(ctx); err != nil {
		t.Fatal(err)
	}
	// Three exit attempts with three in-place outer-door retries each, then a pause.
	if len(g.calls("move")) != 9 || len(g.calls("move_to")) != 6 || e.control.autonomous() || e.landerExited {
		t.Fatalf("exits=%d moves=%d", len(g.calls("move")), len(g.calls("move_to")))
	}
	if notes := explorerNotes(t, e); strings.Count(notes, "exit_lander failed 3 times (exit not confirmed)") != 1 {
		t.Fatal(notes)
	}
	e.controlRequest(explorerTestContext(t), "resume", "", nil, "", "", "", nil, 0, 0)
	if !e.control.autonomous() || !e.control.takeResumed() {
		t.Fatal("resume not recorded")
	}

	// A door that cannot be reached is the other way to be stuck.
	g = &explorerGame{x: 1, stuck: true, actors: explorerHubGame(&explorerHubWorld{}).actors}
	g.actors[1] = explorerTestActor("CrCustomDoor", "far-door", "", 9, 0)
	g.actors = g.actors[:2]
	e = explorerHarness(t, g)
	if r := e.runRoutine(explorerTestContext(t), "exit_lander", nil, "operator"); r.OK || r.Reason != "inner door unreachable" || g.sequence("key") != "" {
		t.Fatalf("result %+v", r)
	}
}

func TestExplorerIndoorPolicy(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	e.nearby = []explorerActor{{Name: "BP_Hub_C /Game/Map.Level:BP_Hub_C_1", Loc: explorerPoint{X: 15}}}
	if !e.indoor(explorerPoint{}) || e.indoor(explorerPoint{X: -1}) {
		t.Fatal("indoors means within 15 m of the hub")
	}
	e.nearby = nil
	for i := range 8 {
		e.nearby = append(e.nearby, explorerActor{Name: string(rune('a' + i)), Kind: "building"})
	}
	if e.indoor(explorerPoint{}) {
		t.Fatal("other buildings are not the hub")
	}

	// The loop leaves the lander before any frontier travel.
	g := explorerHubGame(&explorerHubWorld{})
	e = explorerHarness(t, g)
	ctx, cancel := context.WithCancel(explorerTestContext(t))
	defer cancel()
	inner := g.hook
	g.hook = func(name string, args map[string]any) (any, bool) {
		if name == "move_to" && args["stop_m"] == 2.0 {
			cancel()
		}
		return inner(name, args)
	}
	if err := e.run(ctx); err != nil {
		t.Fatal(err)
	}
	if got := g.sequence("look_at", "move_to", "key", "pause", "move"); !strings.HasPrefix(got, explorerExitSequence+",move_to") {
		t.Fatalf("sequence=%s", got)
	}
}

func TestExplorerFailedObservationDoesNotExplore(t *testing.T) {
	g := &explorerGame{}
	n := 0
	g.hook = func(name string, _ map[string]any) (any, bool) {
		if name != "player_state" {
			return nil, false
		}
		if n++; n == 1 {
			return nil, false
		}
		return map[string]any{}, true // no location
	}
	e := explorerHarness(t, g)
	ctx, cancel := context.WithCancel(explorerTestContext(t))
	defer cancel()
	waits := 0
	e.pause = func(ctx context.Context, _ time.Duration) error {
		if waits++; waits == 3 {
			cancel()
		}
		return ctx.Err()
	}
	if err := e.run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(g.calls("move_to")) != 0 {
		t.Fatal("explored without an observation")
	}
}

func TestDeathRecoveryFlow(t *testing.T) {
	w := &explorerHubWorld{dead: true, deathLoc: explorerPoint{X: 40}, cause: "enemy"}
	g := explorerHubGame(w)
	e := explorerHarness(t, g)
	e.config.Home = &explorerPoint{}
	ctx, cancel := context.WithCancel(explorerTestContext(t))
	defer cancel()
	// On this small grid the death cell and its neighbours cover all but cell
	// -1,0. The explorer visits it and then waits out the danger.
	e.pause = func(ctx context.Context, d time.Duration) error {
		g.mu.Lock()
		g.log = append(g.log, "pause "+d.String())
		g.mu.Unlock()
		if d == explorerYield {
			cancel()
		}
		return ctx.Err()
	}
	if err := e.run(ctx); err != nil {
		t.Fatal(err)
	}
	want := "respawn," + explorerExitSequence + ",move_to,death_site,move_to,look_at,key e/150,pause 1s,key f/150,pause 700ms,death_site,key q/150"
	if got := g.sequence("respawn", "look_at", "move_to", "key", "pause", "move", "death_site"); !strings.HasPrefix(got, want) {
		t.Fatalf("sequence=%s", got)
	}
	moves := g.calls("move_to")
	if len(moves) != 5 || moves[2]["x"] != 40.0 || moves[3]["stop_m"] != .4 || moves[4]["x"] != -40.0 || g.calls("respawn")[0]["point"] != "lander" {
		t.Fatalf("moves=%v", moves)
	}
	notes := explorerNotes(t, e)
	for _, want := range []string{"[death] loc 40.0,0.0,0.0 m; likely_cause enemy; last vitals health=0/100 hydration=12/120; nearest enemy BP_Bug_C at 3.5 m", "looted BP_DeathDropItem_C at 43.0,0.0 m: drop disappeared"} {
		if strings.Count(notes, want) != 1 {
			t.Fatalf("missing %q in %s", want, notes)
		}
	}
	if e.pending != nil || e.died || !e.grid.Cells["1,0"].dangerous() || !e.grid.waiting() || len(e.grid.frontier(explorerPoint{}, nil)) != 0 {
		t.Fatalf("pending=%v died=%v", e.pending, e.died)
	}
	if left := time.Until(time.Unix(e.grid.Cells["1,0"].DangerUntil, 0)); left < 19*time.Minute || left > 20*time.Minute {
		t.Fatalf("danger lasts %v", left)
	}
	b, err := os.ReadFile(e.gridPath())
	if err != nil || !strings.Contains(string(b), "danger_until") {
		t.Fatalf("danger not saved: %v", err)
	}
}

func TestDeathStartWithoutGridRespawnsFirst(t *testing.T) {
	w := &explorerHubWorld{dead: true, deathLoc: explorerPoint{X: 300}}
	g := explorerHubGame(w)
	e := explorerHarness(t, g)
	p, err := e.startLocation(explorerTestContext(t))
	if err != nil || p.X != 1 || len(g.calls("respawn")) != 1 || e.pending == nil {
		t.Fatalf("start=%+v err=%v", p, err)
	}
}

func TestDeathWithOtherCauseLeavesGridOpen(t *testing.T) {
	g := explorerHubGame(&explorerHubWorld{dead: true, deathLoc: explorerPoint{X: 40}, cause: "hydration"})
	e := explorerHarness(t, g)
	if r := e.runRoutine(explorerTestContext(t), "recover_from_death", nil, "operator"); !r.OK || r.Reason != "recovered" {
		t.Fatalf("result %+v", r)
	}
	if e.grid.waiting() {
		t.Fatal("marked danger")
	}
}

func TestDeathRespawnThrottle(t *testing.T) {
	g := &explorerGame{}
	g.hook = func(name string, _ map[string]any) (any, bool) {
		if name == "player_state" {
			return map[string]any{"dead": true}, true
		}
		return nil, false
	}
	e := explorerHarness(t, g)
	clock := time.Unix(1000, 0)
	e.now = func() time.Time { return clock }
	var waits []time.Duration
	e.pause = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		clock = clock.Add(d)
		return nil
	}
	for range 2 {
		if r := e.runRoutine(explorerTestContext(t), "recover_from_death", nil, "explorer"); r.OK || r.Reason != "respawn not confirmed" {
			t.Fatalf("result %+v", r)
		}
		clock = time.Unix(1008, 0) // the first attempt's polls took 8 s
	}
	if len(g.calls("respawn")) != 2 || !slices.Contains(waits, 2*time.Second) || waits[4] != 2*time.Second {
		t.Fatalf("waits=%v", waits)
	}
	if strings.Count(explorerNotes(t, e), "[death]") != 1 {
		t.Fatal("death noted again")
	}
}

func TestDeathStopsRunningRoutine(t *testing.T) {
	g := &explorerGame{}
	e := explorerHarness(t, g)
	call := e.call
	e.call = func(ctx context.Context, name string, args json.RawMessage, timeout time.Duration) map[string]any {
		if name != "move_to" {
			return call(ctx, name, args, timeout)
		}
		b, _ := json.Marshal(map[string]any{"t": time.Now().Unix() + 1, "dead": true})
		if err := os.WriteFile(filepath.Join(e.config.Mailbox, "state.json"), b, 0600); err != nil {
			t.Error(err)
		}
		<-ctx.Done()
		return crewmateToolText("game did not respond", true)
	}
	r := e.runRoutine(explorerTestContext(t), "explore_frontier", nil, "explorer")
	if r.OK || r.Reason != "explorer died" || !e.died || len(g.calls("stop")) != 1 {
		t.Fatalf("result %+v stops=%d", r, len(g.calls("stop")))
	}
	for _, c := range e.grid.Cells {
		if c.Blocked || c.Visited {
			t.Fatalf("grid changed: %+v", c)
		}
	}
	// A stale snapshot is ignored.
	if err := os.WriteFile(filepath.Join(e.config.Mailbox, "state.json"), []byte(`{"t":1,"dead":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if e.snapshotDead(0) {
		t.Fatal("stale death accepted")
	}
}

func TestExplorerEatBackoff(t *testing.T) {
	g := &explorerGame{hydration: []float64{20}}
	e := explorerHarness(t, g)
	clock := time.Unix(1000, 0)
	e.now = func() time.Time { return clock }
	observe := func(times, keys int) {
		t.Helper()
		for range times {
			if _, err := e.observe(explorerTestContext(t)); err != nil {
				t.Fatal(err)
			}
		}
		if got := strings.Count(g.sequence("key"), "key 4/"); got != keys {
			t.Fatalf("food presses=%d, want %d", got, keys)
		}
	}
	observe(5, 2)
	clock = clock.Add(5*time.Minute - time.Second)
	observe(1, 2)
	clock = clock.Add(time.Second)
	observe(5, 3) // one retry, then another backoff
	notes := explorerNotes(t, e)
	if strings.Count(notes, "Food key 4 did not restore") != 1 || strings.Contains(notes, "Routine eat failed") {
		t.Fatal(notes)
	}
}

func TestExplorerThirstPrefersMappedHydrobulb(t *testing.T) {
	g := &explorerGame{hydration: []float64{35}, items: []float64{1, 2}}
	e := explorerHarness(t, g)
	e.grid = newExplorerGrid(explorerPoint{}, 40, 400)
	if err := e.recordActors([]explorerActor{
		{Name: "Map.Level:BP_Gatherable_Hydrobulb_C_1", Class: "CrGatherableBaseActor", Kind: "interactable", Loc: explorerPoint{X: 150}},
	}); err != nil {
		t.Fatal(err)
	}
	g.actors = []any{explorerTestActor("CrGatherableBaseActor", "Map.Level:BP_Gatherable_Plant_h_C_2", "interactable", 10, 0)}
	if _, err := e.stop(explorerTestContext(t), explorerPoint{}); err != nil {
		t.Fatal(err)
	}
	if moves := g.calls("move_to"); len(moves) != 1 || moves[0]["x"] != 150.0 || !strings.Contains(g.sequence("key"), "key e/150") {
		t.Fatalf("moves=%v", moves)
	}
	// At 40% and above, only plants in sight are used.
	e.tried, e.hydration = map[string]bool{}, 0.4
	if a, ok := e.thirstTarget(explorerPoint{}); !ok || a.Loc.X != 10 {
		t.Fatalf("target=%+v", a)
	}
}

func TestExplorerRoutinesRespectInputLock(t *testing.T) {
	g := explorerHubGame(&explorerHubWorld{dead: true})
	e := explorerHarness(t, g)
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	lock := filepath.Join(state, "input.lock")
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"recover_from_death", "exit_lander", "eat"} {
		if r := e.runRoutine(explorerTestContext(t), name, nil, "operator"); r.Reason != inputLockMessage {
			t.Fatalf("%s: %+v", name, r)
		}
	}
	if err := e.respawn(explorerTestContext(t)); err != errInputLocked {
		t.Fatal(err)
	}
	if _, err := e.tool(explorerTestContext(t), "respawn", nil, time.Second); err != errInputLocked {
		t.Fatal(err)
	}
	if err := e.pressKey(explorerTestContext(t), "e"); err != errInputLocked {
		t.Fatal(err)
	}
	if got := g.sequence("respawn", "move_to", "move", "look_at", "key"); got != "" {
		t.Fatalf("input while locked: %s", got)
	}

	// A lock that appears during the exit stops it before the next input.
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	g = explorerHubGame(&explorerHubWorld{})
	e = explorerHarness(t, g)
	e.pause = func(context.Context, time.Duration) error { return os.WriteFile(lock, nil, 0600) }
	r := e.runRoutine(explorerTestContext(t), "exit_lander", nil, "operator")
	if r.Reason != inputLockMessage || len(g.calls("move_to")) != 1 || len(g.calls("move")) != 0 || e.exitFails != 0 {
		t.Fatalf("result %+v moves=%d", r, len(g.calls("move_to")))
	}
}
