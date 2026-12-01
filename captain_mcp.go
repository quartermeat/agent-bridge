package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var captainTools = append(append([]crewmateTool(nil), crewmateTools...), []crewmateTool{
	{"move", "Move relative to control yaw for up to five seconds.", crewmateSchema(map[string]any{"direction": map[string]any{"type": "string", "enum": []string{"forward", "back", "left", "right"}}, "seconds": map[string]any{"type": "number", "exclusiveMinimum": 0, "maximum": 5}, "sprint": map[string]any{"type": "boolean"}}, "direction", "seconds")},
	{"move_to", "Move toward world XY coordinates in metres.", crewmateSchema(map[string]any{"x": map[string]any{"type": "number"}, "y": map[string]any{"type": "number"}, "stop_m": map[string]any{"type": "number", "exclusiveMinimum": 0, "default": 2}, "timeout_s": map[string]any{"type": "number", "exclusiveMinimum": 0, "maximum": 30}, "sprint": map[string]any{"type": "boolean"}}, "x", "y")},
	{"turn", "Turn control rotation by relative degrees.", crewmateSchema(map[string]any{"yaw_deg": map[string]any{"type": "number"}, "pitch_deg": map[string]any{"type": "number"}})},
	{"look_at", "Look at a world point in metres.", crewmateSchema(map[string]any{"x": map[string]any{"type": "number"}, "y": map[string]any{"type": "number"}, "z": map[string]any{"type": "number"}}, "x", "y", "z")},
	{"jump", "Jump with the local pawn.", crewmateSchema(nil)},
	{"stop", "Cancel movement and stop the local pawn.", crewmateSchema(nil)},
	{"action_status", "Read the active action and local position.", crewmateSchema(nil)},
	{"wait", "Let game time pass for up to 30 seconds.", crewmateSchema(map[string]any{"seconds": map[string]any{"type": "number", "exclusiveMinimum": 0, "maximum": 30}}, "seconds")},
	{"screenshot", "Capture the StarRupture game window.", crewmateSchema(nil)},
	{"key", "Send one allowed key to the game window.", crewmateSchema(map[string]any{"key": map[string]any{"type": "string"}, "hold_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 3000}}, "key")},
	{"click", "Click a mouse button in the game window.", crewmateSchema(map[string]any{"button": map[string]any{"type": "integer", "minimum": 1, "maximum": 5}, "hold_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 3000}}, "button")},
	{"mouse_look", "Move the mouse relative to its position.", crewmateSchema(map[string]any{"dx": map[string]any{"type": "integer", "minimum": -2000, "maximum": 2000}, "dy": map[string]any{"type": "integer", "minimum": -2000, "maximum": 2000}}, "dx", "dy")},
	{"move_mouse", "Move to pixel coordinates in the most recent screenshot.", crewmateSchema(map[string]any{"x": map[string]any{"type": "integer"}, "y": map[string]any{"type": "integer"}}, "x", "y")},
	{"click_at", "Click pixel coordinates in the most recent screenshot.", crewmateSchema(map[string]any{"x": map[string]any{"type": "integer"}, "y": map[string]any{"type": "integer"}, "button": map[string]any{"type": "integer", "minimum": 1, "maximum": 5}, "hold_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 3000}}, "x", "y")},
	{"ask_crewmate", "Ask the read-only crewmate for a factual lookup.", crewmateSchema(map[string]any{"question": map[string]any{"type": "string", "minLength": 1, "maxLength": 2000}}, "question")},
	{"note", "Append a Captain note.", crewmateSchema(map[string]any{"text": map[string]any{"type": "string", "minLength": 1}, "kind": map[string]any{"type": "string", "enum": []string{"crewmate-gap", "bug", "idea", "progress"}}}, "text", "kind")},
}...)

func captainRawInputName(name string) bool {
	switch name {
	case "key", "click", "click_at", "move_mouse", "mouse_look":
		return true
	}
	return false
}

func captainRawInputTools() []crewmateTool {
	var tools []crewmateTool
	for _, tool := range captainTools {
		if captainRawInputName(tool.Name) {
			tools = append(tools, tool)
		}
	}
	return tools
}

type captainCommandRunner func(context.Context, []byte, string, ...string) ([]byte, error)

func realCaptainCommand(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if input != nil {
		cmd.Stdin = strings.NewReader(string(input))
	}
	return cmd.Output()
}

// captainDisplayRunner binds every X command, including screenshot capture, to
// one display. The inherited DISPLAY is removed so it cannot override the target.
func captainDisplayRunner(display string) captainCommandRunner {
	return func(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		if input != nil {
			cmd.Stdin = strings.NewReader(string(input))
		}
		env := make([]string, 0, len(os.Environ())+1)
		for _, item := range os.Environ() {
			if !strings.HasPrefix(item, "DISPLAY=") {
				env = append(env, item)
			}
		}
		cmd.Env = append(env, "DISPLAY="+display)
		return cmd.Output()
	}
}

func captainInputDisplay(display string, allowUser bool) (captainCommandRunner, error) {
	if display == "" {
		return realCaptainCommand, nil
	}
	base := strings.Split(display, ".")[0]
	if !strings.HasPrefix(base, ":") || len(base) < 2 || strings.ContainsAny(display, "/\r\n\x00") {
		return nil, errors.New("refusing OS input on the user's display")
	}
	if _, err := strconv.Atoi(strings.TrimPrefix(base, ":")); err != nil {
		return nil, errors.New("refusing OS input on the user's display")
	}
	if !allowUser {
		inherited := strings.Split(os.Getenv("DISPLAY"), ".")[0]
		if base == ":0" || base == inherited {
			return nil, errors.New("refusing OS input on the user's display")
		}
	}
	return captainDisplayRunner(display), nil
}

func captainMCPCommand(args []string) error {
	f := flag.NewFlagSet("captain-mcp", flag.ContinueOnError)
	mailbox := f.String("mailbox", "", "Game mailbox directory")
	notes := f.String("notes", "", "Captain notes file")
	stateDir := f.String("state-dir", "", "Bridge state directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *mailbox == "" || *notes == "" {
		return errors.New("usage: agent-bridge captain-mcp --mailbox DIR --notes PATH --state-dir DIR")
	}
	if *stateDir == "" {
		return errors.New("captain-mcp needs --state-dir")
	}
	return serveCaptainMCP(context.Background(), os.Stdin, os.Stdout, *mailbox, *notes, realCaptainCommand, *stateDir)
}

func serveCaptainMCP(ctx context.Context, in io.Reader, out io.Writer, mailbox, notes string, runner captainCommandRunner, stateDirs ...string) error {
	frame := &captainFrame{}
	var inputMu sync.Mutex
	return serveMailboxMCP(ctx, in, out, mailbox, "captain", captainTools, func(ctx context.Context, name string, raw json.RawMessage) map[string]any {
		if len(stateDirs) > 0 && stateDirs[0] != "" {
			captainStreamEmit(stateDirs[0], captainStreamTurn(stateDirs[0]), "tool", captainToolSummary(name, raw))
		}
		if name == "screenshot" || name == "key" || name == "click" || name == "mouse_look" || name == "move_mouse" || name == "click_at" {
			inputMu.Lock()
			defer inputMu.Unlock()
		}
		return captainCall(ctx, mailbox, notes, runner, frame, name, raw)
	})
}

type captainFrame struct {
	id               string
	width, height    int
	windowW, windowH int
}

func captainCall(ctx context.Context, mailbox, notes string, runner captainCommandRunner, frame *captainFrame, name string, raw json.RawMessage) map[string]any {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return crewmateToolText("invalid arguments", true)
	}
	switch name {
	case "snapshot":
		return crewmateSnapshot(mailbox)
	case "game_notes":
		return gameNotesCall(notes, raw)
	case "game_state", "player_state", "inventory", "containers", "quests", "bindings", "drone_state", "nearby", "find", "inspect":
		return crewmateCallGame(ctx, mailbox, name, raw)
	case "wait":
		seconds, ok := args["seconds"].(float64)
		if !ok || seconds <= 0 || seconds > 30 {
			return crewmateToolText("invalid seconds", true)
		}
		if err := crewmatePause(ctx, time.Duration(seconds*float64(time.Second))); err != nil {
			return crewmateToolText("wait interrupted", true)
		}
		return crewmateToolText("ok", false)
	case "move", "move_to", "turn", "look_at", "jump", "stop", "action_status":
		timeout, err := captainActionTimeout(name, args)
		if err != nil {
			return crewmateToolText(err.Error(), true)
		}
		call := func(ctx context.Context) map[string]any {
			return mailboxCallGame(ctx, mailbox, name, raw, timeout)
		}
		if inputAction(name) {
			return inputGuardedAction(ctx, mailbox, call)
		}
		return call(ctx)
	case "screenshot":
		b, err := captainScreenshot(ctx, runner, frame)
		if err != nil {
			return crewmateToolText(err.Error(), true)
		}
		dims, _ := json.Marshal(map[string]int{"width": frame.width, "height": frame.height, "window_w": frame.windowW, "window_h": frame.windowH})
		return map[string]any{"content": []any{map[string]string{"type": "text", "text": string(dims)}, map[string]string{"type": "image", "data": base64.StdEncoding.EncodeToString(b), "mimeType": "image/png"}}, "isError": false}
	case "key", "click", "mouse_look", "move_mouse", "click_at":
		if err := captainInput(ctx, runner, frame, name, args); err != nil {
			return crewmateToolText(err.Error(), true)
		}
		return crewmateToolText("ok", false)
	case "ask_crewmate":
		q, _ := args["question"].(string)
		if strings.TrimSpace(q) == "" || len(q) > 2000 {
			return crewmateToolText("invalid question", true)
		}
		return captainAskCrewmate(ctx, mailbox, q)
	case "note":
		t, _ := args["text"].(string)
		kind, _ := args["kind"].(string)
		if err := captainNote(notes, kind, t); err != nil {
			return crewmateToolText(err.Error(), true)
		}
		return crewmateToolText("noted", false)
	}
	return crewmateToolText("unknown tool", true)
}

func captainActionTimeout(name string, args map[string]any) (time.Duration, error) {
	var seconds float64
	switch name {
	case "move":
		d, ok := args["direction"].(string)
		if !ok || (d != "forward" && d != "back" && d != "left" && d != "right") {
			return 0, errors.New("invalid direction")
		}
		seconds, ok = args["seconds"].(float64)
		if !ok || seconds <= 0 || seconds > 5 {
			return 0, errors.New("invalid seconds")
		}
	case "move_to":
		if _, ok := args["x"].(float64); !ok {
			return 0, errors.New("invalid x")
		}
		if _, ok := args["y"].(float64); !ok {
			return 0, errors.New("invalid y")
		}
		seconds = 30
		if v, ok := args["timeout_s"]; ok {
			var valid bool
			seconds, valid = v.(float64)
			if !valid || seconds <= 0 || seconds > 30 {
				return 0, errors.New("invalid timeout_s")
			}
		}
	default:
		return crewmateToolTimeout, nil
	}
	return min(time.Duration((seconds+5)*float64(time.Second)), 35*time.Second), nil
}

func captainWindow(ctx context.Context, run captainCommandRunner) (string, error) {
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	b, err := run(c, nil, "xdotool", "search", "--name", "^StarRupture")
	if err != nil {
		return "", errors.New("StarRupture window not found")
	}
	for _, word := range strings.Fields(string(b)) {
		if _, err := strconv.ParseUint(word, 10, 64); err == nil {
			return word, nil
		}
	}
	return "", errors.New("StarRupture window not found")
}

func captainScreenshot(ctx context.Context, run captainCommandRunner, frame *captainFrame) ([]byte, error) {
	*frame = captainFrame{}
	id, err := captainWindow(ctx, run)
	if err != nil {
		return nil, err
	}
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	geometry, err := run(c, nil, "xdotool", "getwindowgeometry", id)
	if err != nil {
		return nil, errors.New("game window geometry failed")
	}
	var windowW, windowH int
	for _, line := range strings.Split(string(geometry), "\n") {
		if _, err := fmt.Sscanf(strings.TrimSpace(line), "Geometry: %dx%d", &windowW, &windowH); err == nil {
			break
		}
	}
	if windowW <= 0 || windowH <= 0 {
		return nil, errors.New("invalid game window geometry")
	}
	b, err := run(c, nil, "import", "-window", id, "png:-")
	if err != nil {
		return nil, errors.New("game screenshot failed")
	}
	if len(b) == 0 || len(b) > 32<<20 {
		return nil, errors.New("invalid game screenshot")
	}
	b, err = run(c, b, "convert", "png:-", "-resize", "1280x>", "png:-")
	if err != nil {
		return nil, errors.New("game screenshot resize failed")
	}
	if len(b) == 0 || len(b) > 16<<20 {
		return nil, errors.New("invalid resized screenshot")
	}
	if len(b) < 24 || string(b[:8]) != "\x89PNG\r\n\x1a\n" || string(b[12:16]) != "IHDR" {
		return nil, errors.New("invalid resized screenshot")
	}
	width, height := binary.BigEndian.Uint32(b[16:20]), binary.BigEndian.Uint32(b[20:24])
	if width == 0 || height == 0 || width > 10000 || height > 10000 {
		return nil, errors.New("invalid resized screenshot")
	}
	*frame = captainFrame{id: id, width: int(width), height: int(height), windowW: windowW, windowH: windowH}
	return b, nil
}

func captainKey(key string) (string, bool) {
	parts := strings.Split(strings.ToLower(key), "+")
	if len(parts) > 2 {
		return "", false
	}
	base := parts[len(parts)-1]
	if len(parts) == 2 {
		if parts[0] == "ctrl" && len(base) == 1 && base[0] >= 'a' && base[0] <= 'z' {
			return "ctrl+" + base, true
		}
		if parts[0] != "shift" {
			return "", false
		}
		if base == "shift" || base == "ctrl" {
			return "", false
		}
	}
	var symbol string
	if len(base) == 1 && (base[0] >= 'a' && base[0] <= 'z' || base[0] >= '0' && base[0] <= '9') {
		symbol = base
	}
	if strings.HasPrefix(base, "f") {
		if n, err := strconv.Atoi(base[1:]); err == nil && n >= 1 && n <= 12 {
			symbol = "F" + strconv.Itoa(n)
		}
	}
	if symbol == "" {
		symbol = map[string]string{"space": "space", "return": "Return", "enter": "Return", "backspace": "BackSpace", "delete": "Delete", "home": "Home", "end": "End", "page_up": "Page_Up", "page_down": "Page_Down", "grave": "grave", "escape": "Escape", "tab": "Tab", "shift": "Shift_L", "ctrl": "Control_L", "up": "Up", "down": "Down", "left": "Left", "right": "Right"}[base]
	}
	if symbol == "" {
		return "", false
	}
	if len(parts) == 2 {
		return "shift+" + symbol, true
	}
	return symbol, true
}

func captainInput(ctx context.Context, run captainCommandRunner, frame *captainFrame, name string, args map[string]any) error {
	if inputLocked() {
		return errInputLocked
	}
	var command []string
	hold := 0
	if v, ok := args["hold_ms"]; ok {
		f, yes := v.(float64)
		if !yes || f < 0 || f > 3000 || f != float64(int(f)) {
			return errors.New("invalid hold_ms")
		}
		hold = int(f)
	}
	switch name {
	case "key":
		key, _ := args["key"].(string)
		key, valid := captainKey(key)
		if !valid {
			return errors.New("invalid key")
		}
		if hold == 0 {
			hold = 120
		}
		if hold > 0 {
			command = []string{"keydown", key}
		} else {
			command = []string{"key", key}
		}
	case "click", "click_at":
		button := 1.0
		if v, exists := args["button"]; exists {
			button, _ = v.(float64)
		} else if name == "click" {
			return errors.New("invalid button")
		}
		ok := button != 0
		if !ok || button < 1 || button > 5 || button != float64(int(button)) {
			return errors.New("invalid button")
		}
		if hold > 0 || name == "click_at" {
			command = []string{"mousedown", strconv.Itoa(int(button))}
		} else {
			command = []string{"click", strconv.Itoa(int(button))}
		}
	case "mouse_look":
		dx, okx := args["dx"].(float64)
		dy, oky := args["dy"].(float64)
		if !okx || !oky || dx != float64(int(dx)) || dy != float64(int(dy)) || dx < -2000 || dx > 2000 || dy < -2000 || dy > 2000 {
			return errors.New("invalid mouse delta")
		}
		command = []string{"mousemove_relative", "--", strconv.Itoa(int(dx)), strconv.Itoa(int(dy))}
	case "move_mouse":
		command = []string{"mousemove"}
	}
	id, err := captainWindow(ctx, run)
	if err != nil {
		return err
	}
	if name == "move_mouse" || name == "click_at" {
		if frame == nil || frame.id == "" || frame.id != id {
			return errors.New("screenshot required before pointer input")
		}
		x, okx := args["x"].(float64)
		y, oky := args["y"].(float64)
		if !okx || !oky || x != float64(int(x)) || y != float64(int(y)) || x < 0 || y < 0 || x >= float64(frame.width) || y >= float64(frame.height) {
			return errors.New("invalid screenshot coordinates")
		}
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second+time.Duration(hold)*time.Millisecond)
	defer cancel()
	// send checks the lock before each injection. A failure caused by the guard
	// killing xdotool is reported as the lock.
	send := func(args ...string) error {
		if inputLocked() {
			return errInputLocked
		}
		_, err := run(c, nil, "xdotool", args...)
		if err != nil && inputLocked() {
			return errInputLocked
		}
		return err
	}
	failed := func(err error, label string) error {
		if errors.Is(err, errInputLocked) {
			return err
		}
		return errors.New(label)
	}
	if err = send("windowactivate", "--sync", id); err != nil {
		return failed(err, "game window activation failed")
	}
	if name == "move_mouse" || name == "click_at" {
		x := int(args["x"].(float64)) * frame.windowW / frame.width
		y := int(args["y"].(float64)) * frame.windowH / frame.height
		if err = send("mousemove", "--window", id, strconv.Itoa(x), strconv.Itoa(y)); err != nil {
			return failed(err, "game pointer movement failed")
		}
		if name == "move_mouse" {
			return nil
		}
	}
	held := hold > 0 || name == "click_at"
	release := func() error {
		up := "keyup"
		if name == "click" || name == "click_at" {
			up = "mouseup"
		}
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer releaseCancel()
		_, err := run(releaseCtx, nil, "xdotool", up, command[1])
		return err
	}
	if inputLocked() { // nothing is held yet, so there is nothing to release
		return errInputLocked
	}
	if err = send(command...); err != nil {
		if held {
			// A killed or timed-out xdotool may already have pressed the input.
			_ = release()
		}
		return failed(err, "game input failed")
	}
	if held {
		var pauseErr error
		if hold > 0 {
			pauseErr = captainHold(c, time.Duration(hold)*time.Millisecond)
		}
		if err = release(); err != nil {
			return errors.New("game input release failed")
		}
		if pauseErr != nil {
			return pauseErr
		}
	}
	if inputLocked() {
		return errInputLocked
	}
	return nil
}

// captainHold waits while an input is held down, ending early on a user lock.
func captainHold(ctx context.Context, d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		if inputLocked() {
			return errInputLocked
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		if err := crewmatePause(ctx, min(remaining, 20*time.Millisecond)); err != nil {
			return err
		}
	}
}

var captainSayCounter atomic.Uint64

func captainAskCrewmate(ctx context.Context, mailbox, question string) map[string]any {
	c, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	tail := &jsonlTail{path: filepath.Join(mailbox, "reply.jsonl")}
	crewmateReqMu.Lock()
	if _, err := tail.poll(); err != nil {
		crewmateReqMu.Unlock()
		return crewmateToolText("crewmate replies unavailable", true)
	}
	tail.started = true
	id := fmt.Sprintf("c-%d-%d", os.Getpid(), captainSayCounter.Add(1))
	err := crewmateAppend(filepath.Join(mailbox, "say.jsonl"), map[string]any{"v": 1, "id": id, "t": time.Now().Unix(), "from": "captain", "text": question})
	crewmateReqMu.Unlock()
	if err != nil {
		return crewmateToolText("crewmate request unavailable", true)
	}
	for {
		lines, err := tail.poll()
		if err != nil {
			return crewmateToolText("crewmate replies unavailable", true)
		}
		for _, line := range lines {
			var reply struct {
				V    int    `json:"v"`
				ID   string `json:"id"`
				Kind string `json:"kind"`
				Text string `json:"text"`
			}
			if json.Unmarshal(line, &reply) == nil && reply.V == 1 && reply.ID == id && (reply.Kind == "reply" || reply.Kind == "error") {
				return crewmateToolText(reply.Text, reply.Kind == "error")
			}
		}
		if crewmatePause(c, crewmatePollInterval) != nil {
			return crewmateToolText("crewmate did not respond", true)
		}
	}
}

func captainNote(path, kind, value string) error {
	if kind != "crewmate-gap" && kind != "bug" && kind != "idea" && kind != "progress" {
		return errors.New("invalid note kind")
	}
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 4000 || strings.ContainsAny(value, "\r\n") {
		return errors.New("invalid note text")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "- %s [%s] %s\n", time.Now().Format(time.RFC3339), kind, value)
	return err
}
