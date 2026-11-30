package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRoutineRegistryAndLogging(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	for _, name := range []string{"exit_lander", "look_around", "eat", "get_food", "loot_container", "gather_plant", "harvest_nearest_ore", "explore_frontier", "status_report", "recover_from_death"} {
		if _, ok := explorerRoutine(name); !ok {
			t.Fatalf("missing %s", name)
		}
	}
	r := e.runRoutine(explorerTestContext(t), "status_report", nil, "crewmate")
	if !r.OK {
		t.Fatal(r)
	}
	b, err := os.ReadFile(e.routinesPath())
	if err != nil || !strings.Contains(string(b), `"by":"crewmate"`) {
		t.Fatalf("log %s %v", b, err)
	}
}
func TestExplorerControlOpsAndPeerUID(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	ctx := explorerTestContext(t)
	if r := e.controlRequest(ctx, "list_routines", "", nil, "", "", "", nil, 0, 0); r["ok"] != true {
		t.Fatal(r)
	}
	if r := e.controlRequest(ctx, "set_mode", "", nil, "manual", "", "", nil, 0, 0); r["ok"] != true || e.control.autonomous() {
		t.Fatal(r)
	}
	if r := e.controlRequest(ctx, "run_routine", "status_report", nil, "", "crewmate", "", nil, 0, 0); r["ok"] != true {
		t.Fatal(r)
	}
	if r := e.controlRequest(ctx, "pause", "", nil, "", "", "", nil, 0, 0); r["paused"] != true {
		t.Fatal(r)
	}
	if r := e.controlRequest(ctx, "resume", "", nil, "", "", "", nil, 0, 0); r["paused"] != false {
		t.Fatal(r)
	}
	if r := e.controlRequest(ctx, "map_query", "", nil, "", "", "", nil, 0, 0); r["ok"] != true {
		t.Fatal(r)
	}
	before := explorerUIDCheck
	explorerUIDCheck = func(net.Conn) bool { return false }
	defer func() { explorerUIDCheck = before }()
	client, server := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() { e.handleControlConn(ctx, server); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("rejected peer not closed")
	}
}

// explorerSocket serves the control socket from a short path, since unix socket
// paths are limited to about 100 bytes.
func explorerSocket(t *testing.T, e *explorer) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ex")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	e.config.StateDir = dir
	if err := os.MkdirAll(filepath.Join(dir, "explorer"), 0700); err != nil {
		t.Fatal(err)
	}
	stop, err := e.startControl(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
}

// explorerBlockMoves makes every move_to wait until its context ends. It reports
// each started move and each stop.
func explorerBlockMoves(e *explorer) (moving, stopped chan struct{}) {
	moving, stopped = make(chan struct{}, 8), make(chan struct{}, 8)
	next := e.call
	e.call = func(ctx context.Context, name string, args json.RawMessage, timeout time.Duration) map[string]any {
		switch name {
		case "move_to":
			moving <- struct{}{}
			<-ctx.Done()
			return crewmateToolText("game did not respond", true)
		case "stop":
			stopped <- struct{}{}
		}
		return next(ctx, name, args, timeout)
	}
	return moving, stopped
}

func explorerAwait[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
	panic("unreachable")
}

func TestExplorerRepliesDuringRoutineAndPauseInterrupts(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	moving, stopped := explorerBlockMoves(e)
	explorerSocket(t, e)
	e.publish()
	ctx := explorerTestContext(t)
	call := func(op string) map[string]any {
		t.Helper()
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		r := explorerControlCall(c, e.config.StateDir, op, map[string]any{"by": "operator"})
		if r["ok"] != true {
			t.Fatalf("%s: %v", op, r)
		}
		return r
	}
	done := make(chan map[string]any, 1)
	go func() {
		done <- e.controlRequest(ctx, "run_routine", "explore_frontier", nil, "", "operator", "", nil, 0, 0)
	}()
	explorerAwait(t, moving, "move")
	status := call("status")
	if control := status["control"].(map[string]any); control["running"] != "explore_frontier" || control["paused"] != true || status["cells"] != float64(len(e.grid.Cells)) {
		t.Fatal(status)
	}
	call("map_query")
	call("pause")
	if r := explorerAwait(t, done, "routine"); r["reason"] != errExplorerInterrupted.Error() {
		t.Fatal(r)
	}
	explorerAwait(t, stopped, "stop")
	for _, c := range e.grid.Cells {
		if c.Blocked || c.Visited {
			t.Fatalf("interrupted move changed %+v", c)
		}
	}
	if !call("status")["control"].(map[string]any)["paused"].(bool) {
		t.Fatal("pause was lost when the routine ended")
	}
	rows := call("status")["last_routines"].([]any)
	if len(rows) != 1 || strings.Contains(explorerNotes(t, e), "Routine explore_frontier failed") {
		t.Fatalf("rows %v", rows)
	}
}

func TestExplorerPauseInterruptsLoop(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	moving, stopped := explorerBlockMoves(e)
	e.pause = func(ctx context.Context, _ time.Duration) error { return crewmatePause(ctx, time.Millisecond) }
	ctx, cancel := context.WithCancel(explorerTestContext(t))
	done := make(chan error, 1)
	go func() { done <- e.run(ctx) }()
	defer func() {
		cancel()
		if err := explorerAwait(t, done, "exit"); err != nil {
			t.Error(err)
		}
	}()
	for range 2 { // the loop works again after a resume
		explorerAwait(t, moving, "move")
		e.controlRequest(ctx, "pause", "", nil, "", "operator", "", nil, 0, 0)
		explorerAwait(t, stopped, "stop")
		e.controlRequest(ctx, "resume", "", nil, "", "operator", "", nil, 0, 0)
	}
}

func TestExplorerPauseInterruptsHarvestBurst(t *testing.T) {
	g := &explorerGame{quests: []any{explorerTestQuest("Mine", "Collect titanium ore", 0)}}
	g.actors = []any{explorerTestActor("Ore_C", "ore-1", "ore", 2, 0)}
	e := explorerHarness(t, g)
	e.nearby = []explorerActor{{Class: "Ore_C", Name: "ore-1", Kind: "ore", Loc: explorerPoint{X: 2}}}
	firing := make(chan struct{}, 8)
	e.input = func(ctx context.Context, name string, _ map[string]any) error {
		if name != "click" {
			return nil
		}
		firing <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	ctx := explorerTestContext(t)
	done := make(chan map[string]any, 1)
	go func() {
		done <- e.controlRequest(ctx, "run_routine", "harvest_nearest_ore", nil, "", "operator", "", nil, 0, 0)
	}()
	explorerAwait(t, firing, "burst")
	e.controlRequest(ctx, "pause", "", nil, "", "operator", "", nil, 0, 0)
	if r := explorerAwait(t, done, "routine"); r["reason"] != errExplorerInterrupted.Error() {
		t.Fatal(r)
	}
	if len(firing) != 0 {
		t.Fatal("fired again after pause")
	}
}

func TestExplorerPauseCancelsWaitingRoutine(t *testing.T) {
	g := &explorerGame{}
	e := explorerHarness(t, g)
	ctx := explorerTestContext(t)
	e.control.workMu.Lock()
	done := make(chan map[string]any, 1)
	go func() {
		done <- e.controlRequest(ctx, "run_routine", "look_around", nil, "", "operator", "", nil, 0, 0)
	}()
	for deadline := time.Now().Add(time.Second); e.control.autonomous(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("routine not waiting")
		}
	}
	if r := e.controlRequest(ctx, "pause", "", nil, "", "operator", "", nil, 0, 0); r["paused"] != true {
		t.Fatal(r)
	}
	e.control.workMu.Unlock()
	if r := explorerAwait(t, done, "routine"); r["reason"] != errExplorerInterrupted.Error() || len(g.calls("turn")) != 0 {
		t.Fatal(r)
	}
}

func TestExplorerAutoResumeOwnership(t *testing.T) {
	for _, c := range []struct {
		name  string
		ops   []string // op:by, run after the turn starts
		prior string   // op:by, run before it
		want  bool
	}{
		{"crewmate pause", []string{"pause:crewmate"}, "", true},
		{"repeated crewmate pause", []string{"pause:crewmate", "pause:crewmate"}, "", true},
		{"no pause", nil, "", false},
		{"earlier crewmate pause", []string{"pause:crewmate"}, "pause:crewmate", false},
		{"earlier human pause", []string{"pause:crewmate"}, "pause:operator", false},
		{"later human pause", []string{"pause:crewmate", "pause:operator"}, "", false},
		{"double super", []string{"pause:crewmate", "pause:double-super"}, "", false},
		{"human manual mode", []string{"pause:crewmate", "set_mode:operator"}, "", false},
		{"already resumed", []string{"pause:crewmate", "resume:crewmate"}, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := explorerHarness(t, &explorerGame{})
			ctx := explorerTestContext(t)
			do := func(step string) {
				op, by, _ := strings.Cut(step, ":")
				if r := e.controlRequest(ctx, op, "", nil, "manual", by, "", nil, 0, 0); r["ok"] != true {
					t.Fatal(r)
				}
			}
			if c.prior != "" {
				do(c.prior)
				time.Sleep(time.Millisecond)
			}
			since := time.Now().Format(time.RFC3339Nano)
			for _, step := range c.ops {
				do(step)
			}
			r := e.controlRequest(ctx, "auto_resume", "", map[string]any{"since": since}, "", "", "", nil, 0, 0)
			if r["resumed"] != c.want {
				t.Fatal(r)
			}
		})
	}
}

func TestExplorerAutoResumeNeverOverridesInputLock(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	t.Setenv("HOME", t.TempDir())
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	since := time.Now()
	e.controlRequest(explorerTestContext(t), "pause", "", nil, "", "crewmate", "", nil, 0, 0)
	lock := filepath.Join(state, "input.lock")
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if e.control.autoResume(since) {
		t.Fatal("resumed while locked")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if e.control.autoResume(since) || e.control.autonomous() {
		t.Fatal("resumed after unlock")
	}
}

func TestExplorerMCPAndCrewmateAngelTools(t *testing.T) {
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
	if err := serveExplorerMCP(context.Background(), in, &out, t.TempDir(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	var msg struct {
		Result struct {
			Tools []crewmateTool `json:"tools"`
		} `json:"result"`
	}
	if json.Unmarshal(out.Bytes(), &msg) != nil {
		t.Fatal(out.String())
	}
	for _, name := range []string{"run_routine", "map_query", "screenshot", "move_to"} {
		if !mailboxAllowedTool(msg.Result.Tools, name) {
			t.Fatalf("missing %s", name)
		}
	}
	for _, name := range []string{"key", "click", "click_at", "move_mouse", "mouse_look"} {
		if mailboxAllowedTool(msg.Result.Tools, name) {
			t.Fatalf("OS input exposed by default: %s", name)
		}
	}
	for _, name := range []string{"input_action", "ui_take_all", "ui_close"} {
		if !mailboxAllowedTool(msg.Result.Tools, name) {
			t.Fatalf("missing in-game tool: %s", name)
		}
	}
	out.Reset()
	if err := serveExplorerMCP(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), &out, t.TempDir(), t.TempDir(), true); err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(out.Bytes(), &msg) != nil || !mailboxAllowedTool(msg.Result.Tools, "key") {
		t.Fatal("--os-input did not expose raw input")
	}
	plain, angel := crewmateMCPTools(false), crewmateMCPTools(true)
	if !mailboxAllowedTool(plain, "explorer_status") || !mailboxAllowedTool(plain, "map_query") || !mailboxAllowedTool(plain, "hotbar") || mailboxAllowedTool(plain, "hotbar_assign") || mailboxAllowedTool(plain, "hotbar_use") || mailboxAllowedTool(plain, "explorer_pause") || !mailboxAllowedTool(angel, "explorer_pause") || !mailboxAllowedTool(angel, "explorer_run_routine") || !mailboxAllowedTool(angel, "hotbar_assign") || !mailboxAllowedTool(angel, "hotbar_use") {
		t.Fatal("angel tool boundary")
	}
	if mailboxAllowedTool(angel, "key") || !mailboxAllowedTool(angel, "input_action") || !mailboxAllowedTool(angel, "ui_take_all") || !mailboxAllowedTool(angel, "ui_close") || !mailboxAllowedTool(crewmateMCPTools(true, true), "key") {
		t.Fatal("angel input boundary")
	}
	missing := explorerMCPCall(context.Background(), t.TempDir(), "explorer_status", json.RawMessage(`{}`), "crewmate")
	text, ok := explorerText(missing)
	if !ok || !strings.Contains(text, "explorer not running") {
		t.Fatal(missing)
	}
}

func TestExplorerScreenshotLookupDoesNotRunXdotool(t *testing.T) {
	var names []string
	run := func(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
		names = append(names, name)
		if name == "xdotool" {
			t.Fatal("xdotool invoked")
		}
		if len(args) > 1 && args[1] == "-tree" {
			return []byte(`0x200001 "StarRupture": ("StarRupture" "StarRupture")`), nil
		}
		return []byte("Width: 1920\nHeight: 1080\n"), nil
	}
	search, err := explorerReadOnlyCommandWithRunner(context.Background(), run, nil, "xdotool", "search", "--name", "^StarRupture")
	if err != nil || string(search) != "2097153" {
		t.Fatalf("search %q: %v", search, err)
	}
	geometry, err := explorerReadOnlyCommandWithRunner(context.Background(), run, nil, "xdotool", "getwindowgeometry", string(search))
	if err != nil || string(geometry) != "Geometry: 1920x1080" {
		t.Fatalf("geometry %q: %v", geometry, err)
	}
	if len(names) != 2 || names[0] != "xwininfo" || names[1] != "xwininfo" {
		t.Fatalf("commands: %v", names)
	}
}

func TestCrewmateAngelPromptAndMCPConfig(t *testing.T) {
	c, err := newAngelCrewmateClaude(t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(c.commandArgs, "\n")
	if !strings.Contains(joined, "--angel") || !strings.Contains(joined, "pause the explorer first") || strings.Contains(joined, "You cannot act in the world yet") {
		t.Fatal(joined)
	}
}
func TestExplorerMapQuery(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	if err := e.recordActors([]explorerActor{{Name: "ore1", Kind: "ore", Loc: explorerPoint{X: 2}}, {Name: "ore2", Kind: "ore", Loc: explorerPoint{X: 20}}, {Name: "plant", Kind: "interactable", Loc: explorerPoint{X: 3}}}); err != nil {
		t.Fatal(err)
	}
	near := &explorerPoint{}
	rows, err := e.mapQuery("ore", near, 10, 10)
	if err != nil || len(rows) != 1 || rows[0]["name"] != "ore1" {
		t.Fatalf("%v %v", rows, err)
	}
	if _, err := os.Stat(filepath.Join(e.config.StateDir, "explorer", "map.jsonl")); err != nil {
		t.Fatal(err)
	}
}
