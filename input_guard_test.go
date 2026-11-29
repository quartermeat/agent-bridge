package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// inputGuardHome isolates the lock in a temporary HOME and keeps the guard away
// from the host's processes.
func inputGuardHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGENT_BRIDGE_STATE_DIR", "")
	kill := inputGuardKill
	inputGuardKill = func() {}
	t.Cleanup(func() { inputGuardKill = kill })
	state, err := root()
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func inputGuardTestLock(t *testing.T, state string) {
	t.Helper()
	if err := inputGuardWriteLock(state); err != nil {
		t.Fatal(err)
	}
}

func TestInputGuardDoubleTap(t *testing.T) {
	type ev struct {
		ms      int
		super   bool
		pressed bool
	}
	down := func(ms int) ev { return ev{ms, true, true} }
	up := func(ms int) ev { return ev{ms, true, false} }
	other := func(ms int, pressed bool) ev { return ev{ms, false, pressed} }
	for _, tc := range []struct {
		name   string
		events []ev
		want   []int // times at which the detector fires
	}{
		{"double", []ev{down(0), up(80), down(160), up(240)}, []int{240}},
		{"exactly 400 ms", []ev{down(0), up(80), down(300), up(400)}, []int{400}},
		{"slow", []ev{down(0), up(80), down(500), up(580)}, nil},
		{"second release late", []ev{down(0), up(80), down(350), up(450)}, nil},
		{"single", []ev{down(0), up(80)}, nil},
		{"other key between", []ev{down(0), up(80), other(100, true), other(120, false), down(160), up(240)}, nil},
		{"super shortcut", []ev{down(0), other(20, true), other(40, false), up(80), down(160), up(240)}, nil},
		{"other release only", []ev{down(0), up(80), other(100, false), down(160), up(240)}, []int{240}},
		{"long first press", []ev{down(0), up(300), down(320), up(390)}, nil},
		{"long second press", []ev{down(0), up(50), down(80), up(380)}, nil},
		{"autorepeat", []ev{down(0), down(40), up(80), down(160), up(240)}, []int{240}},
		{"triple fires once", []ev{down(0), up(50), down(100), up(150), down(200), up(250)}, []int{150}},
		{"late pair restarts", []ev{down(0), up(80), down(350), up(450), down(500), up(580)}, []int{580}},
	} {
		var d inputTapDetector
		var got []int
		for _, e := range tc.events {
			if d.event(inputGuardEvent{at: time.UnixMilli(int64(1000 + e.ms)), super: e.super, pressed: e.pressed}) {
				got = append(got, e.ms)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: fired at %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestInputGuardTriggerAndResume(t *testing.T) {
	state := inputGuardHome(t)
	mailbox := t.TempDir()
	kills := 0
	inputGuardKill = func() {
		if !inputLocked() {
			t.Error("xdotool killed before the lock was written")
		}
		kills++
	}

	var mu sync.Mutex
	var ops []string
	if err := os.MkdirAll(filepath.Dir(explorerSocketPath(state)), 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", explorerSocketPath(state))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var req struct{ Op string }
			if json.NewDecoder(conn).Decode(&req) == nil {
				mu.Lock()
				ops = append(ops, req.Op)
				mu.Unlock()
				_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true})
			}
			conn.Close()
		}
	}()

	var calls []string
	run := func(_ context.Context, name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return errors.New("best effort")
	}
	if err := inputGuardLock(state, mailbox, run); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(state, "input.lock")
	first, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	var lock struct{ T, By string }
	if err := json.Unmarshal(first, &lock); err != nil || lock.T == "" || lock.By != "double-super" {
		t.Fatalf("lock %q %v", first, err)
	}
	if st, err := os.Stat(lockPath); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("lock mode %v %v", st, err)
	}
	want := []string{
		"xdotool keyup Shift_L Shift_R Control_L Control_R Alt_L Alt_R Super_L Super_R w a s d e",
		"xdotool mouseup 1", "xdotool mouseup 2", "xdotool mouseup 3",
		"notify-send -u critical Agent input stopped Run: agent-bridge input resume",
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls %q", calls)
	}
	req, err := os.ReadFile(filepath.Join(mailbox, "req.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var stop struct {
		V        int
		ID, Tool string
		Args     map[string]any
	}
	if err := json.Unmarshal(bytes.TrimSpace(req), &stop); err != nil || stop.V != 1 || !strings.HasPrefix(stop.ID, "r-lock-") || stop.Tool != "stop" || stop.Args == nil {
		t.Fatalf("request %q %v", req, err)
	}
	for _, name := range []string{"input.lock", "captain.stop"} {
		if _, err := os.Stat(filepath.Join(mailbox, name)); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	if !slices.Equal(ops, []string{"pause"}) {
		t.Fatalf("socket ops %v", ops)
	}
	mu.Unlock()

	// A repeat keeps the original lock and asserts the stop again.
	if err := inputGuardLock(state, mailbox, run); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(lockPath); !bytes.Equal(first, again) || kills != 2 {
		t.Fatalf("repeat changed the lock or skipped the kill (%d)", kills)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(state, ".input.lock-*")); len(leftovers) != 0 {
		t.Fatalf("temporary files %v", leftovers)
	}

	if err := inputCommand([]string{"status"}); err != nil {
		t.Fatal(err)
	}
	if err := inputGuardResume(state, mailbox); err != nil {
		t.Fatal(err)
	}
	if inputLocked() {
		t.Fatal("still locked")
	}
	for _, name := range []string{"input.lock", "captain.stop"} {
		if _, err := os.Stat(filepath.Join(mailbox, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s remains: %v", name, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(ops, "resume") {
		t.Fatal("resume reached the explorer")
	}
	if err := inputGuardResume(state, mailbox); err != nil {
		t.Fatalf("repeated resume: %v", err)
	}
}

func TestInputGuardTriggerWithoutMailboxOrExplorer(t *testing.T) {
	state := inputGuardHome(t)
	mailbox := filepath.Join(t.TempDir(), "absent")
	if err := inputGuardLock(state, mailbox, func(context.Context, string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mailbox); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mailbox created: %v", err)
	}
	// A state-directory override cannot hide the default lock.
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	if !inputLocked() {
		t.Fatal("override hid the lock")
	}
}

func TestInputGuardLockRefusesTools(t *testing.T) {
	state := inputGuardHome(t)
	mailbox := t.TempDir()
	inputGuardTestLock(t, state)
	var calls []string
	runner := func(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	// captain-mcp and explorer-mcp both dispatch these through captainCall.
	for name, args := range map[string]string{
		"key": `{"key":"e"}`, "click": `{"button":1}`, "click_at": `{"x":1,"y":1}`, "move_mouse": `{"x":1,"y":1}`, "mouse_look": `{"dx":1,"dy":1}`,
		"move": `{"direction":"forward","seconds":1}`, "move_to": `{"x":1,"y":1}`, "turn": `{"yaw_deg":1}`, "look_at": `{"x":1,"y":1,"z":1}`, "jump": `{}`,
	} {
		r := captainCall(context.Background(), mailbox, "", runner, &captainFrame{}, name, json.RawMessage(args))
		if text, _ := explorerText(r); r["isError"] != true || text != inputLockMessage {
			t.Errorf("%s: %v", name, r)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("commands ran: %v", calls)
	}
	if _, err := os.Stat(filepath.Join(mailbox, "req.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mailbox written: %v", err)
	}
	// Read-only tools keep working.
	if err := os.WriteFile(filepath.Join(mailbox, "state.json"), []byte(`{"t":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if r := captainCall(context.Background(), mailbox, "", runner, &captainFrame{}, "snapshot", json.RawMessage(`{}`)); r["isError"] != false {
		t.Fatalf("snapshot %v", r)
	}
}

func TestInputGuardLockDuringInput(t *testing.T) {
	for _, tc := range []struct {
		name, lockOn string
		fail         bool
		want         []string
	}{
		{"during hold", "keydown", false, []string{"windowactivate --sync 123", "keydown w", "keyup w"}},
		{"keydown killed", "keydown", true, []string{"windowactivate --sync 123", "keydown w", "keyup w"}},
		{"before keydown", "windowactivate", false, []string{"windowactivate --sync 123"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := inputGuardHome(t)
			var calls []string
			runner := func(_ context.Context, _ []byte, _ string, args ...string) ([]byte, error) {
				if args[0] == "search" {
					return []byte("123\n"), nil
				}
				calls = append(calls, strings.Join(args, " "))
				if args[0] == tc.lockOn {
					inputGuardTestLock(t, state)
					if tc.fail {
						return nil, errors.New("signal: killed")
					}
				}
				return nil, nil
			}
			started := time.Now()
			err := captainInput(context.Background(), runner, &captainFrame{}, "key", map[string]any{"key": "w", "hold_ms": 3000.0})
			if !errors.Is(err, errInputLocked) || !slices.Equal(calls, tc.want) {
				t.Fatalf("%v %q", err, calls)
			}
			if time.Since(started) > 2*time.Second {
				t.Fatal("hold was not cut short")
			}
		})
	}
}

func TestInputGuardLockDuringMailboxAction(t *testing.T) {
	state := inputGuardHome(t)
	mailbox := t.TempDir()
	r := inputGuardedAction(context.Background(), mailbox, func(ctx context.Context) map[string]any {
		inputGuardTestLock(t, state)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Error("in-flight action was not cancelled")
		}
		return crewmateToolText("{}", false)
	})
	if text, _ := explorerText(r); text != inputLockMessage {
		t.Fatalf("result %v", r)
	}
	req, err := os.ReadFile(filepath.Join(mailbox, "req.jsonl"))
	if err != nil || !bytes.Contains(req, []byte(`"tool":"stop"`)) {
		t.Fatalf("no stop %q %v", req, err)
	}
}

func TestInputGuardExplorerRoutinesAndControl(t *testing.T) {
	state := inputGuardHome(t)
	g := &explorerGame{}
	e := explorerHarness(t, g)
	ctx := explorerTestContext(t)
	inputGuardTestLock(t, state)

	for _, r := range explorerRoutines {
		if r.Name == "status_report" {
			continue
		}
		if got := e.runRoutine(ctx, r.Name, nil, "test"); got.OK || got.Reason != inputLockMessage {
			t.Errorf("%s: %+v", r.Name, got)
		}
	}
	for _, name := range []string{"move", "move_to", "turn", "look_at", "jump"} {
		if _, err := e.tool(ctx, name, nil, time.Second); !errors.Is(err, errInputLocked) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.move(ctx, explorerPoint{X: 1}, 2); !errors.Is(err, errInputLocked) {
		t.Fatalf("move: %v", err)
	}
	if got := g.sequence("move", "move_to", "turn", "look_at", "jump", "key", "click", "stop"); got != "" {
		t.Fatalf("game received %q", got)
	}
	if got := e.runRoutine(ctx, "status_report", nil, "test"); !got.OK {
		t.Fatalf("status_report: %+v", got)
	}
	for _, request := range [][2]string{{"resume", ""}, {"set_mode", "autonomous"}} {
		reply := e.controlRequest(ctx, request[0], "", nil, request[1], "", "", nil, 0, 0)
		if reply["ok"] != false || reply["reason"] != inputLockMessage {
			t.Fatalf("%s: %v", request[0], reply)
		}
	}
}

func TestInputGuardExplorerLoopStaysPaused(t *testing.T) {
	state := inputGuardHome(t)
	g := &explorerGame{}
	e := explorerHarness(t, g)
	mailbox := e.config.Mailbox
	if err := inputGuardLock(state, mailbox, func(context.Context, string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if e.stopRequested() {
		t.Fatal("the guard's stop file would end the explorer")
	}
	ctx, cancel := context.WithCancel(explorerTestContext(t))
	defer cancel()
	idle := 0
	e.pause = func(ctx context.Context, d time.Duration) error {
		idle++
		switch idle {
		case 3: // unlocking must not resume the explorer
			if err := inputGuardResume(state, mailbox); err != nil {
				t.Error(err)
			}
		case 8:
			cancel()
		}
		return ctx.Err()
	}
	if err := e.run(ctx); err != nil {
		t.Fatal(err)
	}
	if idle != 8 || e.control.state()["paused"] != true {
		t.Fatalf("idle %d state %v", idle, e.control.state())
	}
	if got := g.sequence("move", "move_to", "turn", "look_at", "jump", "key", "click"); got != "" {
		t.Fatalf("explorer acted: %q", got)
	}
	if reply := e.controlRequest(context.Background(), "resume", "", nil, "", "", "", nil, 0, 0); reply["paused"] != false {
		t.Fatalf("explicit resume: %v", reply)
	}
	// An operator's own stop file still ends the explorer.
	if err := os.WriteFile(filepath.Join(mailbox, "captain.stop"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !e.stopRequested() {
		t.Fatal("operator stop file ignored")
	}
}

// x11TestReply builds a reply packet with the given body after byte 8.
func x11TestReply(size int, fill func([]byte)) []byte {
	b := make([]byte, size)
	b[0] = x11Reply
	x11le.PutUint32(b[4:], uint32((size-32)/4))
	fill(b)
	return b
}

func x11TestKey(kind uint16, at, keycode uint32, source uint16) []byte {
	b := make([]byte, 40) // a GenericEvent with eight extra bytes of valuators
	b[0], b[1] = x11GenericEvent, 131
	x11le.PutUint32(b[4:], 2)
	x11le.PutUint16(b[8:], kind)
	x11le.PutUint32(b[12:], at)
	x11le.PutUint32(b[16:], keycode)
	x11le.PutUint16(b[20:], source)
	return b
}

func TestInputGuardX11Watch(t *testing.T) {
	var server bytes.Buffer
	setup := make([]byte, 8+32+4+8+40)
	setup[0] = 1
	x11le.PutUint16(setup[6:], uint16((len(setup)-8)/4))
	body := setup[8:]
	x11le.PutUint16(body[16:], 3)          // vendor length, padded to 4
	body[20], body[21] = 1, 1              // one screen, one pixmap format
	body[26], body[27] = 8, 11             // keycodes
	x11le.PutUint32(body[32+4+8:], 0x1234) // first root window
	server.Write(setup)
	server.Write(x11TestReply(32, func(b []byte) { b[8], b[9] = 1, 131 }))
	server.Write(x11TestReply(32, func(b []byte) { x11le.PutUint16(b[8:], 2); x11le.PutUint16(b[10:], 2) }))
	// Devices: a physical keyboard (ID 8) and the XTEST keyboard (ID 5).
	var devices []byte
	for _, d := range []struct {
		id    uint16
		name  string
		class int
	}{{8, "AT keyboard", 8}, {5, "Virtual core XTEST keyboard", 0}} {
		row := make([]byte, 12+x11Pad(len(d.name))+d.class)
		x11le.PutUint16(row, d.id)
		x11le.PutUint16(row[2:], xiSlaveKeyboard)
		x11le.PutUint16(row[8:], uint16(len(d.name)))
		copy(row[12:], d.name)
		if d.class > 0 {
			x11le.PutUint16(row[6:], 1)
			x11le.PutUint16(row[12+x11Pad(len(d.name))+2:], uint16(d.class/4))
		}
		devices = append(devices, row...)
	}
	server.Write(x11TestReply(32+len(devices), func(b []byte) { x11le.PutUint16(b[8:], 2); copy(b[32:], devices) }))
	// Keycodes 8..11, two keysyms each: 'a', Super_L, Super_R, none.
	server.Write(x11TestReply(32+4*8, func(b []byte) {
		b[1] = 2
		x11le.PutUint32(b[32:], 'a')
		x11le.PutUint32(b[32+8:], x11SuperL)
		x11le.PutUint32(b[32+16:], x11SuperR)
	}))
	// An XTEST double tap is ignored. An XTEST key during a real double tap
	// (Super_L, then Super_R) does not interrupt it.
	at := uint32(1000)
	for _, source := range []uint16{5, 5} {
		server.Write(x11TestKey(xiRawKeyPress, at, 9, source))
		server.Write(x11TestKey(xiRawKeyRelease, at+40, 9, source))
		at += 80
	}
	server.Write(x11TestKey(xiRawKeyPress, 5000, 9, 8))
	server.Write(x11TestKey(xiRawKeyRelease, 5050, 9, 8))
	server.Write(x11TestKey(xiRawKeyPress, 5060, 8, 5))
	server.Write(x11TestKey(xiRawKeyPress, 5100, 10, 8))
	server.Write(x11TestKey(xiRawKeyRelease, 5150, 10, 8))

	var sent bytes.Buffer
	ready, fired := 0, 0
	err := x11Watch(bufio.NewReader(&server), &sent, []byte("0123456789abcdef"), func() { ready++ }, func() { fired++ })
	if !errors.Is(err, io.EOF) || ready != 1 || fired != 1 {
		t.Fatalf("err %v ready %d fired %d", err, ready, fired)
	}
	// XISelectEvents on the root window: raw key events from all master devices.
	selection := []byte{131, xiSelectEvents, 5, 0, 0x34, 0x12, 0, 0, 1, 0, 0, 0, 1, 0, 1, 0, 0, 0x60, 0, 0}
	if !bytes.Contains(sent.Bytes(), selection) {
		t.Fatalf("selection not sent: %v", sent.Bytes())
	}
}

func TestInputGuardX11DisplayAndCookie(t *testing.T) {
	for display, want := range map[string]string{":0": "0", "unix:1.0": "1", "": "", "host:0": "", ":../x": ""} {
		got, err := x11Display(display)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q = %q %v", display, got, err)
		}
	}
	entry := func(family byte, fields ...string) []byte {
		b := []byte{255, 255} // FamilyWild
		if family == 0 {
			b = []byte{1, 0} // FamilyLocal, 256
		}
		for _, f := range fields {
			b = append(b, 0, byte(len(f)))
			b = append(b, f...)
		}
		return b
	}
	data := slices.Concat(
		entry(1, "", "", "MIT-MAGIC-COOKIE-1", "wild"),
		entry(0, "box", "1", "MIT-MAGIC-COOKIE-1", "other display"),
		entry(0, "box", "0", "MIT-MAGIC-COOKIE-1", "local"),
	)
	if got := x11Cookie(data, "box", "0"); string(got) != "local" {
		t.Fatalf("cookie %q", got)
	}
	if got := x11Cookie(data, "renamed", "0"); string(got) != "wild" {
		t.Fatalf("fallback cookie %q", got)
	}
	if got := x11Cookie([]byte{1, 0, 0, 9}, "box", "0"); got != nil {
		t.Fatalf("truncated %q", got)
	}
}
