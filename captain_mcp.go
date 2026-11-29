package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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
	{"screenshot", "Capture the StarRupture game window.", crewmateSchema(nil)},
	{"key", "Send one allowed key to the game window.", crewmateSchema(map[string]any{"key": map[string]any{"type": "string"}, "hold_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 3000}}, "key")},
	{"click", "Click a mouse button in the game window.", crewmateSchema(map[string]any{"button": map[string]any{"type": "integer", "minimum": 1, "maximum": 5}, "hold_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 3000}}, "button")},
	{"mouse_look", "Move the mouse relative to its position.", crewmateSchema(map[string]any{"dx": map[string]any{"type": "integer", "minimum": -2000, "maximum": 2000}, "dy": map[string]any{"type": "integer", "minimum": -2000, "maximum": 2000}}, "dx", "dy")},
	{"ask_crewmate", "Ask the read-only crewmate for a factual lookup.", crewmateSchema(map[string]any{"question": map[string]any{"type": "string", "minLength": 1, "maxLength": 2000}}, "question")},
	{"note", "Append a Captain note.", crewmateSchema(map[string]any{"text": map[string]any{"type": "string", "minLength": 1}, "kind": map[string]any{"type": "string", "enum": []string{"crewmate-gap", "bug", "idea", "progress"}}}, "text", "kind")},
}...)

type captainCommandRunner func(context.Context, []byte, string, ...string) ([]byte, error)

func realCaptainCommand(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if input != nil {
		cmd.Stdin = strings.NewReader(string(input))
	}
	return cmd.Output()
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
	return serveMailboxMCP(ctx, in, out, mailbox, "captain", captainTools, func(ctx context.Context, name string, raw json.RawMessage) map[string]any {
		if len(stateDirs) > 0 && stateDirs[0] != "" {
			captainStreamEmit(stateDirs[0], captainStreamTurn(stateDirs[0]), "tool", captainToolSummary(name, raw))
		}
		return captainCall(ctx, mailbox, notes, runner, name, raw)
	})
}

func captainCall(ctx context.Context, mailbox, notes string, runner captainCommandRunner, name string, raw json.RawMessage) map[string]any {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return crewmateToolText("invalid arguments", true)
	}
	switch name {
	case "snapshot":
		return crewmateSnapshot(mailbox)
	case "game_state", "player_state", "inventory", "drone_state", "nearby", "find", "inspect":
		return crewmateCallGame(ctx, mailbox, name, raw)
	case "move", "move_to", "turn", "look_at", "jump", "stop", "action_status":
		timeout, err := captainActionTimeout(name, args)
		if err != nil {
			return crewmateToolText(err.Error(), true)
		}
		return mailboxCallGame(ctx, mailbox, name, raw, timeout)
	case "screenshot":
		b, err := captainScreenshot(ctx, runner)
		if err != nil {
			return crewmateToolText(err.Error(), true)
		}
		return map[string]any{"content": []any{map[string]string{"type": "image", "data": base64.StdEncoding.EncodeToString(b), "mimeType": "image/png"}}, "isError": false}
	case "key", "click", "mouse_look":
		if err := captainInput(ctx, runner, name, args); err != nil {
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

func captainScreenshot(ctx context.Context, run captainCommandRunner) ([]byte, error) {
	id, err := captainWindow(ctx, run)
	if err != nil {
		return nil, err
	}
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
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
	return b, nil
}

var captainKeyName = regexp.MustCompile(`^(?:[a-zA-Z0-9]|space|Return|Escape|Tab|shift|ctrl|F(?:[1-9]|1[0-2])|Up|Down|Left|Right)$`)

func captainInput(ctx context.Context, run captainCommandRunner, name string, args map[string]any) error {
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
		if !captainKeyName.MatchString(key) {
			return errors.New("invalid key")
		}
		if key == "shift" {
			key = "Shift_L"
		}
		if key == "ctrl" {
			key = "Control_L"
		}
		if hold > 0 {
			command = []string{"keydown", key}
		} else {
			command = []string{"key", key}
		}
	case "click":
		button, ok := args["button"].(float64)
		if !ok || button < 1 || button > 5 || button != float64(int(button)) {
			return errors.New("invalid button")
		}
		if hold > 0 {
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
	}
	id, err := captainWindow(ctx, run)
	if err != nil {
		return err
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second+time.Duration(hold)*time.Millisecond)
	defer cancel()
	if _, err = run(c, nil, "xdotool", "windowactivate", "--sync", id); err != nil {
		return errors.New("game window activation failed")
	}
	if _, err = run(c, nil, "xdotool", command...); err != nil {
		return errors.New("game input failed")
	}
	if hold > 0 {
		up := "keyup"
		if name == "click" {
			up = "mouseup"
		}
		pauseErr := crewmatePause(c, time.Duration(hold)*time.Millisecond)
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer releaseCancel()
		if _, err = run(releaseCtx, nil, "xdotool", up, command[1]); err != nil {
			return errors.New("game input release failed")
		}
		if pauseErr != nil {
			return pauseErr
		}
	}
	return nil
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
