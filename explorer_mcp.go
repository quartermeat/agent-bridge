package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

var explorerOperatorTools = []crewmateTool{
	{"status", "Read explorer status.", crewmateSchema(nil)},
	{"explorer_status", "Read explorer status.", crewmateSchema(nil)},
	{"list_routines", "List available routines.", crewmateSchema(nil)},
	{"run_routine", "Run an explorer routine.", crewmateSchema(map[string]any{"name": map[string]any{"type": "string"}, "args": map[string]any{"type": "object"}}, "name")},
	{"pause", "Pause autonomous work.", crewmateSchema(nil)},
	{"resume", "Resume autonomous work.", crewmateSchema(nil)},
	{"set_mode", "Select manual or autonomous mode.", crewmateSchema(map[string]any{"mode": map[string]any{"type": "string", "enum": []string{"manual", "autonomous"}}}, "mode")},
	explorerReadTools[1],
}

func explorerMCPCommand(args []string) error {
	f := flag.NewFlagSet("explorer-mcp", flag.ContinueOnError)
	state := f.String("state-dir", "", "Bridge state directory")
	mailbox := f.String("mailbox", "", "Game mailbox directory")
	osInput := f.Bool("os-input", false, "Allow legacy OS keyboard and mouse input")
	inputDisplay := f.String("input-display", "", "Private X display for OS input and screenshots")
	allowUserDisplay := f.Bool("allow-user-display", false, "Allow OS input on the inherited display")
	if err := f.Parse(args); err != nil {
		return err
	}
	var emptyDisplay bool
	f.Visit(func(option *flag.Flag) {
		if option.Name == "input-display" && *inputDisplay == "" {
			emptyDisplay = true
		}
	})
	if emptyDisplay && !*allowUserDisplay {
		return errors.New("refusing OS input on the user's display")
	}
	if f.NArg() != 0 {
		return errors.New("usage: agent-bridge explorer-mcp [--state-dir DIR] [--mailbox DIR]")
	}
	var err error
	if *state == "" {
		*state, err = root()
		if err != nil {
			return err
		}
	}
	if *mailbox == "" {
		*mailbox, err = defaultCrewmateMailbox()
		if err != nil {
			return err
		}
	}
	runner, err := captainInputDisplay(*inputDisplay, *allowUserDisplay)
	if err != nil {
		return err
	}
	return serveExplorerMCPWithRunner(context.Background(), os.Stdin, os.Stdout, *mailbox, *state, *osInput || *inputDisplay != "", runner)
}
func serveExplorerMCP(ctx context.Context, in io.Reader, out io.Writer, mailbox, state string, osInput ...bool) error {
	allowOS := len(osInput) > 0 && osInput[0]
	return serveExplorerMCPWithRunner(ctx, in, out, mailbox, state, allowOS, realCaptainCommand)
}
func serveExplorerMCPWithRunner(ctx context.Context, in io.Reader, out io.Writer, mailbox, state string, allowOS bool, runner captainCommandRunner) error {
	tools := make([]crewmateTool, 0, len(captainTools)+len(explorerOperatorTools))
	for _, tool := range captainTools {
		if tool.Name != "ask_crewmate" && tool.Name != "note" && (allowOS || !captainRawInputName(tool.Name)) {
			tools = append(tools, tool)
		}
	}
	tools = append(tools, explorerOperatorTools...)
	tools = append(tools, objectivesTool)
	tools = append(tools, explorerAngelTools[:3]...)
	tools = append(tools, inGameInputTools...)
	frame := &captainFrame{}
	var inputMu sync.Mutex
	return serveMailboxMCP(ctx, in, out, mailbox, "explorer", tools, func(ctx context.Context, name string, raw json.RawMessage) map[string]any {
		for _, tool := range explorerOperatorTools {
			if tool.Name == name {
				return explorerMCPCall(ctx, state, name, raw, "operator")
			}
		}
		if name == "screenshot" || name == "key" || name == "click" || name == "mouse_look" || name == "move_mouse" || name == "click_at" {
			inputMu.Lock()
			defer inputMu.Unlock()
		}
		if name == "hotbar" || name == objectivesTool.Name {
			return crewmateCallGame(ctx, mailbox, name, raw)
		}
		if name == "hotbar_assign" || name == "hotbar_use" || name == "input_action" || name == "ui_take_all" || name == "ui_close" {
			return inputGuardedAction(ctx, mailbox, func(ctx context.Context) map[string]any { return crewmateCallGame(ctx, mailbox, name, raw) })
		}
		if name == "screenshot" && !allowOS {
			readOnly := func(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
				return explorerReadOnlyCommandWithRunner(ctx, runner, input, name, args...)
			}
			return captainCall(ctx, mailbox, defaultCaptainNotes(state), readOnly, frame, name, raw)
		}
		return captainCall(ctx, mailbox, defaultCaptainNotes(state), runner, frame, name, raw)
	})
}

// captainScreenshot asks its runner for window lookup and geometry. Translate
// those read-only queries to xwininfo so explorer never starts xdotool by default.
func explorerReadOnlyCommand(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
	return explorerReadOnlyCommandWithRunner(ctx, realCaptainCommand, input, name, args...)
}

func explorerReadOnlyCommandWithRunner(ctx context.Context, run captainCommandRunner, input []byte, name string, args ...string) ([]byte, error) {
	if name != "xdotool" || len(args) == 0 {
		return run(ctx, input, name, args...)
	}
	switch args[0] {
	case "search":
		b, err := run(ctx, nil, "xwininfo", "-root", "-tree")
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.Contains(line, `"StarRupture`) {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			id, err := strconv.ParseUint(fields[0], 0, 64)
			if err == nil {
				return []byte(strconv.FormatUint(id, 10)), nil
			}
		}
	case "getwindowgeometry":
		if len(args) != 2 {
			break
		}
		b, err := run(ctx, nil, "xwininfo", "-id", args[1])
		if err != nil {
			return nil, err
		}
		var width, height string
		for _, line := range strings.Split(string(b), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			switch strings.TrimSuffix(fields[0], ":") {
			case "Width":
				width = fields[1]
			case "Height":
				height = fields[1]
			}
		}
		if _, err := strconv.Atoi(width); err == nil {
			if _, err := strconv.Atoi(height); err == nil {
				return []byte("Geometry: " + width + "x" + height), nil
			}
		}
	}
	return nil, errors.New("StarRupture window not found")
}
func explorerMCPCall(ctx context.Context, state, name string, raw json.RawMessage, by string) map[string]any {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return crewmateToolText("invalid arguments", true)
	}
	op := name
	switch name {
	case "status":
		op = "status"
	case "explorer_status":
		op = "status"
	case "explorer_pause":
		op = "pause"
	case "explorer_resume":
		op = "resume"
	case "explorer_set_mode":
		op = "set_mode"
	case "explorer_run_routine":
		op = "run_routine"
	case "explorer_list_routines":
		op = "list_routines"
	}
	args["by"] = by
	result := explorerControlCall(ctx, state, op, args)
	b, _ := json.Marshal(result)
	ok, _ := result["ok"].(bool)
	return crewmateToolText(string(b), !ok)
}
