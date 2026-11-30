package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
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
	if err := f.Parse(args); err != nil {
		return err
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
	return serveExplorerMCP(context.Background(), os.Stdin, os.Stdout, *mailbox, *state)
}
func serveExplorerMCP(ctx context.Context, in io.Reader, out io.Writer, mailbox, state string) error {
	tools := make([]crewmateTool, 0, len(captainTools)+len(explorerOperatorTools))
	for _, tool := range captainTools {
		if tool.Name != "ask_crewmate" && tool.Name != "note" {
			tools = append(tools, tool)
		}
	}
	tools = append(tools, explorerOperatorTools...)
	tools = append(tools, objectivesTool)
	tools = append(tools, explorerAngelTools[:3]...)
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
		if name == "hotbar_assign" || name == "hotbar_use" {
			return inputGuardedAction(ctx, mailbox, func(ctx context.Context) map[string]any { return crewmateCallGame(ctx, mailbox, name, raw) })
		}
		return captainCall(ctx, mailbox, defaultCaptainNotes(state), realCaptainCommand, frame, name, raw)
	})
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
