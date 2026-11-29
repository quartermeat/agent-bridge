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
	for _, name := range []string{"exit_lander", "look_around", "eat", "gather_plant", "harvest_nearest_ore", "explore_frontier", "status_report"} {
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
func TestRoutineExitLanderCandidateAndFallback(t *testing.T) {
	cases := []struct {
		name     string
		actors   []any
		want     string
		attempts float64
	}{
		{"nearest", []any{explorerTestActor("BP_Door_C", "door-near", "building", 8, 0), explorerTestActor("BP_Hatch_C", "hatch-far", "building", 15, 0)}, "door-near", 1},
		{"fallback", []any{explorerTestActor("BP_Door_C", "door-short", "building", 2, 0), explorerTestActor("BP_Hatch_C", "hatch-next", "building", 9, 0)}, "hatch-next", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := &explorerGame{actors: tc.actors}
			e := explorerHarness(t, g)
			r := e.runRoutine(explorerTestContext(t), "exit_lander", nil, "operator")
			if !r.OK || r.Evidence["candidate"] != tc.want {
				t.Fatalf("result %+v", r)
			}
			moves := g.calls("move_to")
			if len(moves) != int(tc.attempts) || moves[0]["stop_m"] != 1.5 || moves[0]["timeout_s"] != 20.0 {
				t.Fatalf("moves %+v", moves)
			}
			if !strings.Contains(g.sequence("key"), "key e/150") {
				t.Fatal("E not pressed")
			}
		})
	}
}
func TestRoutineExitLanderStuckProbe(t *testing.T) {
	g := &explorerGame{actors: []any{explorerTestActor("BP_Door_C", "door", "building", 8, 0)}, stuck: true}
	e := explorerHarness(t, g)
	r := e.runRoutine(explorerTestContext(t), "exit_lander", nil, "explorer")
	if r.OK || r.Reason != "exit not confirmed" {
		t.Fatal(r)
	}
	if len(g.calls("turn")) == 0 || len(g.calls("move")) == 0 || len(g.calls("move_to")) != 2 {
		t.Fatalf("probe %s", g.sequence("move_to", "turn", "move"))
	}
}
func TestExplorerIndoorPolicy(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	p := explorerPoint{}
	for i := range 6 {
		e.nearby = append(e.nearby, explorerActor{Name: string(rune('a' + i)), Kind: "building", Loc: p})
	}
	if !e.indoor(p) {
		t.Fatal("did not select exit indoors")
	}
	e.nearby = e.nearby[:5]
	if e.indoor(p) {
		t.Fatal("selected exit outdoors")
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

func TestExplorerPauseWaitsForActiveWork(t *testing.T) {
	e := explorerHarness(t, &explorerGame{})
	ctx := explorerTestContext(t)
	e.control.workMu.Lock()
	done := make(chan map[string]any, 1)
	go func() { done <- e.controlRequest(ctx, "pause", "", nil, "", "", "", nil, 0, 0) }()
	deadline := time.After(time.Second)
	for e.control.autonomous() {
		select {
		case <-deadline:
			t.Fatal("pause did not register")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	select {
	case <-done:
		t.Fatal("pause returned before work completed")
	default:
	}
	e.control.workMu.Unlock()
	select {
	case r := <-done:
		if r["ok"] != true {
			t.Fatal(r)
		}
	case <-time.After(time.Second):
		t.Fatal("pause did not finish")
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
	plain, angel := crewmateMCPTools(false), crewmateMCPTools(true)
	if !mailboxAllowedTool(plain, "explorer_status") || !mailboxAllowedTool(plain, "map_query") || mailboxAllowedTool(plain, "explorer_pause") || !mailboxAllowedTool(angel, "explorer_pause") || !mailboxAllowedTool(angel, "explorer_run_routine") {
		t.Fatal("angel tool boundary")
	}
	missing := explorerMCPCall(context.Background(), t.TempDir(), "explorer_status", json.RawMessage(`{}`), "crewmate")
	text, ok := explorerText(missing)
	if !ok || !strings.Contains(text, "explorer not running") {
		t.Fatal(missing)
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
