package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const crewmateToolTimeout = 5 * time.Second

type crewmateTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func crewmateSchema(properties map[string]any, required ...string) map[string]any {
	if properties == nil {
		properties = map[string]any{}
	}
	s := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) != 0 {
		s["required"] = required
	}
	return s
}

var crewmateTools = []crewmateTool{
	{"game_state", "Read the map, game state, time, weather, player and enemy counts.", crewmateSchema(nil)},
	{"player_state", "Read local player position, movement, attributes, condition and equipment.", crewmateSchema(map[string]any{"index": map[string]any{"type": "integer", "minimum": 0, "default": 0}})},
	{"inventory", "Read local player inventory items and counts.", crewmateSchema(nil)},
	{"containers", "Read nearby storage containers and contents.", crewmateSchema(map[string]any{"radius_m": map[string]any{"type": "number", "exclusiveMinimum": 0}, "limit": map[string]any{"type": "integer", "minimum": 1}})},
	{"quests", "Read active quest objectives and progress.", crewmateSchema(nil)},
	{"bindings", "Read game input bindings.", crewmateSchema(map[string]any{"filter": map[string]any{"type": "string"}})},
	{"drone_state", "Read all floating drones, owners, transforms and active pawn status.", crewmateSchema(nil)},
	{"nearby", "Find interesting actors near the player, sorted by distance.", crewmateSchema(map[string]any{
		"radius_m": map[string]any{"type": "number", "exclusiveMinimum": 0, "default": 50},
		"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 40}, "filter": map[string]any{"type": "string"}})},
	{"find", "Find live instances of a short class name.", crewmateSchema(map[string]any{
		"class": map[string]any{"type": "string", "minLength": 1}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 20}}, "class")},
	{"inspect", "Read one object's reflected properties at depth one.", crewmateSchema(map[string]any{
		"object": map[string]any{"type": "string", "minLength": 1}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "default": 120}}, "object")},
	{"snapshot", "Read the latest cached game state and its age, plus mod version.", crewmateSchema(nil)},
	{"game_notes", "Read shared learned facts; optionally filter lines case-insensitively.", crewmateSchema(map[string]any{"query": map[string]any{"type": "string"}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000}})},
}

var explorerReadTools = []crewmateTool{
	{"explorer_status", "Read explorer control state and recent routines.", crewmateSchema(nil)},
	{"map_query", "Query the explorer's discovered actor map.", crewmateSchema(map[string]any{"kind": map[string]any{"type": "string"}, "near": map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "number"}, "y": map[string]any{"type": "number"}}}, "radius_m": map[string]any{"type": "number", "minimum": 0}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000}})},
}

// objectivesTool is kept out of crewmateTools, which the Captain also uses.
var objectivesTool = crewmateTool{"objectives", "Read the visible quest HUD: objective titles and task text, without done flags.", crewmateSchema(nil)}

var explorerAngelTools = []crewmateTool{
	{"hotbar", "Read the active hotbar slot.", crewmateSchema(nil)},
	{"hotbar_assign", "Assign a matching consumable to a hotbar slot.", crewmateSchema(map[string]any{"item": map[string]any{"type": "string"}, "index": map[string]any{"type": "integer", "minimum": 0, "maximum": 9}}, "item", "index")},
	{"hotbar_use", "Use a hotbar slot and report vital changes.", crewmateSchema(map[string]any{"index": map[string]any{"type": "integer", "minimum": 0, "maximum": 9}}, "index")},
	{"explorer_pause", "Pause autonomous explorer work.", crewmateSchema(nil)},
	{"explorer_resume", "Resume autonomous explorer work.", crewmateSchema(nil)},
	{"explorer_run_routine", "Run a named explorer routine.", crewmateSchema(map[string]any{"name": map[string]any{"type": "string"}, "args": map[string]any{"type": "object"}}, "name")},
	{"explorer_set_mode", "Set manual or autonomous explorer mode.", crewmateSchema(map[string]any{"mode": map[string]any{"type": "string", "enum": []string{"manual", "autonomous"}}}, "mode")},
	{"explorer_list_routines", "List explorer routines.", crewmateSchema(nil)},
}

var inGameInputTools = []crewmateTool{
	{"input_action", "Inject an allowed in-game action.", crewmateSchema(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"Interact", "WeaponPrimaryFire", "Jump", "Sprint", "Crouch", "Dash", "Reload", "EquipBuildingTool", "EquipNextWeapon", "EquipUnarmed", "OpenInventory", "Flashlight"}}, "hold_ms": map[string]any{"type": "integer", "minimum": 0, "maximum": 3000}}, "action")},
	{"ui_take_all", "Take all items from the open container.", crewmateSchema(nil)},
	{"ui_close", "Close the open container.", crewmateSchema(nil)},
}

func crewmateMCPTools(angel bool, osInput ...bool) []crewmateTool {
	tools := append(append([]crewmateTool{}, crewmateTools...), explorerReadTools...)
	tools = append(tools, objectivesTool, explorerAngelTools[0]) // hotbar is read-only
	if angel {
		tools = append(tools, explorerAngelTools[1:]...)
		tools = append(tools, inGameInputTools...)
		if len(osInput) > 0 && osInput[0] {
			tools = append(tools, captainRawInputTools()...)
			for _, tool := range captainTools {
				if tool.Name == "screenshot" {
					tools = append(tools, tool)
					break
				}
			}
		}
	}
	return tools
}

func crewmateMCPCommand(args []string) error {
	f := flag.NewFlagSet("crewmate-mcp", flag.ContinueOnError)
	mailbox := f.String("mailbox", "", "Game mailbox directory")
	notes := f.String("notes", "", "Shared Captain notes file")
	stateDir := f.String("state-dir", "", "Bridge state directory")
	angel := f.Bool("angel", false, "Enable explorer operator tools")
	watch := f.Bool("watch", false, "Enable the watch turn's actions-needed note tool")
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
	if f.NArg() != 0 || *mailbox == "" {
		return errors.New("usage: agent-bridge crewmate-mcp --mailbox DIR [--notes PATH]")
	}
	if *notes == "" {
		if *stateDir == "" {
			var err error
			*stateDir, err = root()
			if err != nil {
				return err
			}
		}
		*notes = defaultCaptainNotes(*stateDir)
	}
	if *stateDir == "" {
		var err error
		*stateDir, err = root()
		if err != nil {
			return err
		}
	}
	runner, err := captainInputDisplay(*inputDisplay, *allowUserDisplay)
	if err != nil {
		return err
	}
	return serveCrewmateExplorerMCPWithRunner(context.Background(), os.Stdin, os.Stdout, *mailbox, *notes, *stateDir, *angel, *watch, *osInput || *inputDisplay != "", runner)
}

func serveCrewmateMCP(ctx context.Context, in io.Reader, out io.Writer, mailbox string, notesPath ...string) error {
	notes := ""
	if len(notesPath) > 0 {
		notes = notesPath[0]
	}
	return serveMailboxMCP(ctx, in, out, mailbox, "crewmate", crewmateTools, func(ctx context.Context, name string, args json.RawMessage) map[string]any {
		if name == "snapshot" {
			return crewmateSnapshot(mailbox)
		}
		if name == "game_notes" {
			return gameNotesCall(notes, args)
		}
		return crewmateCallGame(ctx, mailbox, name, args)
	})
}

func serveCrewmateExplorerMCP(ctx context.Context, in io.Reader, out io.Writer, mailbox, notes, stateDir string, angel bool, flags ...bool) error {
	watch, osInput := false, false
	if len(flags) > 0 {
		watch = flags[0]
	}
	if len(flags) > 1 {
		osInput = flags[1]
	}
	return serveCrewmateExplorerMCPWithRunner(ctx, in, out, mailbox, notes, stateDir, angel, watch, osInput, realCaptainCommand)
}
func serveCrewmateExplorerMCPWithRunner(ctx context.Context, in io.Reader, out io.Writer, mailbox, notes, stateDir string, angel, watch, osInput bool, runner captainCommandRunner) error {
	tools := crewmateMCPTools(angel, osInput)
	if watch {
		tools = append(tools, crewmateWatchNoteTool)
	}
	frame := &captainFrame{}
	var frameMu sync.Mutex
	return serveMailboxMCP(ctx, in, out, mailbox, "crewmate", tools, func(ctx context.Context, name string, args json.RawMessage) map[string]any {
		if name == crewmateWatchNoteTool.Name {
			return crewmateWatchNoteCall(notes, args)
		}
		if name == "explorer_status" || name == "map_query" || strings.HasPrefix(name, "explorer_") {
			return explorerMCPCall(ctx, stateDir, name, args, "crewmate")
		}
		if name == "snapshot" {
			return crewmateSnapshot(mailbox)
		}
		if name == "game_notes" {
			return gameNotesCall(notes, args)
		}
		if name == "hotbar_assign" || name == "hotbar_use" || name == "input_action" || name == "ui_take_all" || name == "ui_close" {
			return inputGuardedAction(ctx, mailbox, func(ctx context.Context) map[string]any { return crewmateCallGame(ctx, mailbox, name, args) })
		}
		if osInput && (captainRawInputName(name) || name == "screenshot") {
			frameMu.Lock()
			defer frameMu.Unlock()
			return captainCall(ctx, mailbox, notes, runner, frame, name, args)
		}
		return crewmateCallGame(ctx, mailbox, name, args)
	})
}

func gameNotesCall(path string, raw json.RawMessage) map[string]any {
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || args.Limit < 0 || args.Limit > 1000 {
		return crewmateToolText("invalid notes arguments", true)
	}
	notes, err := readGameNotes(path, args.Query, args.Limit, gameNotesMaxBytes)
	if err != nil {
		return crewmateToolText("game notes unavailable", true)
	}
	return crewmateToolText(notes, false)
}

func serveMailboxMCP(ctx context.Context, in io.Reader, out io.Writer, mailbox, serverName string, tools []crewmateTool, call func(context.Context, string, json.RawMessage) map[string]any) error {
	enc := json.NewEncoder(out)
	var writeMu sync.Mutex
	send := func(v any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = enc.Encode(v)
	}
	reply := func(id json.RawMessage, result any) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	rpcError := func(id json.RawMessage, code int, message string) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
	}
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 64<<10), 8<<20)
	var wg sync.WaitGroup
	defer wg.Wait()
	for s.Scan() {
		var m mcpMessage
		if json.Unmarshal(s.Bytes(), &m) != nil {
			rpcError(nil, -32700, "parse error")
			continue
		}
		if len(m.ID) == 0 || string(m.ID) == "null" {
			continue
		}
		switch m.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.ProtocolVersion == "" {
				p.ProtocolVersion = "2024-11-05"
			}
			reply(m.ID, map[string]any{"protocolVersion": p.ProtocolVersion,
				"capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo":   map[string]string{"name": serverName, "version": "0.35.0"}})
		case "ping":
			reply(m.ID, map[string]any{})
		case "tools/list":
			reply(m.ID, map[string]any{"tools": tools})
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(m.Params, &p) != nil || !mailboxAllowedTool(tools, p.Name) {
				rpcError(m.ID, -32602, "unknown tool")
				continue
			}
			if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
				p.Arguments = json.RawMessage("{}")
			}
			var obj map[string]json.RawMessage
			if json.Unmarshal(p.Arguments, &obj) != nil || obj == nil {
				rpcError(m.ID, -32602, "invalid arguments")
				continue
			}
			wg.Add(1)
			go func(id json.RawMessage, name string, args json.RawMessage) {
				defer wg.Done()
				reply(id, call(ctx, name, args))
			}(append(json.RawMessage(nil), m.ID...), p.Name, append(json.RawMessage(nil), p.Arguments...))
		default:
			rpcError(m.ID, -32601, "method not found")
		}
	}
	return s.Err()
}

func crewmateAllowedTool(name string) bool {
	return mailboxAllowedTool(crewmateTools, name)
}

func mailboxAllowedTool(tools []crewmateTool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func crewmateToolText(body string, isError bool) map[string]any {
	return map[string]any{"content": []any{map[string]string{"type": "text", "text": body}}, "isError": isError}
}

var crewmateReqCounter atomic.Uint64
var crewmateReqMu sync.Mutex

func crewmateCallGame(ctx context.Context, mailbox, name string, args json.RawMessage) map[string]any {
	return mailboxCallGame(ctx, mailbox, name, args, crewmateToolTimeout)
}

func mailboxCallGame(ctx context.Context, mailbox, name string, args json.RawMessage, timeout time.Duration) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	respTail := &jsonlTail{path: filepath.Join(mailbox, "resp.jsonl")}
	// Capture EOF before writing the request. The mutex also serializes rotation
	// and append across concurrent calls in this MCP process.
	crewmateReqMu.Lock()
	if _, err := respTail.poll(); err != nil {
		crewmateReqMu.Unlock()
		return crewmateToolText("game response unavailable", true)
	}
	respTail.started = true // a response file created later must be read from byte 0
	id := fmt.Sprintf("r-%d-%d", os.Getpid(), crewmateReqCounter.Add(1))
	err := crewmateAppend(filepath.Join(mailbox, "req.jsonl"), map[string]any{
		"v": 1, "id": id, "tool": name, "args": args,
	})
	crewmateReqMu.Unlock()
	if err != nil {
		return crewmateToolText("game request unavailable", true)
	}
	for {
		lines, err := respTail.poll()
		if err != nil {
			return crewmateToolText("game response unavailable", true)
		}
		for _, line := range lines {
			var resp struct {
				V      int             `json:"v"`
				ID     string          `json:"id"`
				OK     bool            `json:"ok"`
				Result json.RawMessage `json:"result"`
				Error  string          `json:"error"`
			}
			if json.Unmarshal(line, &resp) != nil || resp.V != 1 || resp.ID != id {
				continue
			}
			if !resp.OK {
				if resp.Error == "" {
					resp.Error = "game tool failed"
				}
				return crewmateToolText(resp.Error, true)
			}
			if !json.Valid(resp.Result) {
				return crewmateToolText("invalid game response", true)
			}
			return crewmateToolText(string(resp.Result), false)
		}
		if crewmatePause(ctx, crewmatePollInterval) != nil {
			return crewmateToolText("game did not respond", true)
		}
	}
}

func crewmateSnapshot(mailbox string) map[string]any {
	b, err := os.ReadFile(filepath.Join(mailbox, "state.json"))
	if err != nil || len(b) > 32<<10 {
		return crewmateToolText("game state unavailable", true)
	}
	var state map[string]any
	if json.Unmarshal(b, &state) != nil || state == nil {
		return crewmateToolText("invalid game state", true)
	}
	stamp, ok := state["t"].(float64)
	if !ok {
		return crewmateToolText("game state timestamp unavailable", true)
	}
	age := time.Since(time.Unix(int64(stamp), 0)).Seconds()
	if age < 0 {
		age = 0
	}
	state["age_s"] = math.Round(age*10) / 10
	if hello, err := os.ReadFile(filepath.Join(mailbox, "hello.json")); err == nil && len(hello) <= 4096 {
		var h struct {
			ModVersion string `json:"mod_version"`
		}
		if json.Unmarshal(hello, &h) == nil && h.ModVersion != "" {
			state["mod_version"] = h.ModVersion
		}
	}
	result, err := json.Marshal(state)
	if err != nil {
		return crewmateToolText("invalid game state", true)
	}
	return crewmateToolText(string(result), false)
}

func crewmateAngelCommand(args []string, ctx context.Context) error {
	if err := os.Chdir(os.Getenv("HOME")); err != nil {
		return err
	}
	f := flag.NewFlagSet("crewmate", flag.ContinueOnError)
	mailbox := f.String("mailbox", "", "Game mailbox directory")
	state := f.String("state-dir", "", "Bridge state directory")
	notes := f.String("notes", "", "Shared notes file")
	angel := f.Bool("angel", false, "Enable explorer operator tools")
	watch := f.Bool("watch", false, "Watch the explorer and start turns on triggers")
	osInput := f.Bool("os-input", false, "Allow legacy OS keyboard and mouse input")
	inputDisplay := f.String("input-display", "", "Private X display for OS input and screenshots")
	allowUserDisplay := f.Bool("allow-user-display", false, "Allow OS input on the inherited display")
	watchEvery := f.Duration("watch-every", crewmateWatchEvery, "Shortest time between watch turns")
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
	if f.NArg() != 0 || !*angel || *watchEvery <= 0 {
		return errors.New("usage: agent-bridge crewmate --angel [--mailbox DIR] [--state-dir DIR] [--notes PATH] [--watch [--watch-every 5m]]")
	}
	var err error
	if *mailbox == "" {
		*mailbox, err = defaultCrewmateMailbox()
		if err != nil {
			return err
		}
	}
	if *state == "" {
		*state, err = root()
		if err != nil {
			return err
		}
	}
	if *notes == "" {
		*notes = defaultCaptainNotes(*state)
	}
	var watcher *crewmateWatcher
	if *watch {
		watcher, err = newCrewmateWatcher(*mailbox, *state, *notes, true, *watchEvery, log.Printf)
		if err != nil {
			return err
		}
	}
	if _, err := captainInputDisplay(*inputDisplay, *allowUserDisplay); err != nil {
		return err
	}
	return runAngelCrewmateWithDisplay(ctx, *mailbox, *state, *notes, watcher, *osInput || *inputDisplay != "", *inputDisplay, *allowUserDisplay)
}
func newAngelCrewmateClaude(mailbox, state, notes string, osInput ...bool) (*voiceClaude, error) {
	allow := len(osInput) > 0 && osInput[0]
	return newAngelCrewmateClaudeWithDisplay(mailbox, state, notes, allow, "", false)
}
func newAngelCrewmateClaudeWithDisplay(mailbox, state, notes string, osInput bool, display string, allowUser bool) (*voiceClaude, error) {
	c, err := newCrewmateClaude(mailbox, state, notes)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	mcpArgs := []string{"crewmate-mcp", "--mailbox", mailbox, "--notes", notes, "--state-dir", state, "--angel"}
	if osInput {
		mcpArgs = append(mcpArgs, "--os-input")
	}
	if display != "" {
		mcpArgs = append(mcpArgs, "--input-display", display)
	}
	if allowUser {
		mcpArgs = append(mcpArgs, "--allow-user-display")
	}
	config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"crewmate": map[string]any{"type": "stdio", "command": self, "args": mcpArgs}}})
	for i, arg := range c.commandArgs {
		if strings.HasPrefix(arg, "--mcp-config=") {
			c.commandArgs[i] = "--mcp-config=" + string(config)
		}
		if arg == crewmateInstructions {
			c.commandArgs[i] = strings.Replace(crewmateInstructions, "You cannot act in the world yet; say so if asked. ", "", 1) + " In angel mode, you may run explorer routines to help or investigate; pause the explorer first; resume when done; tell the player what you did."
		}
	}
	return c, nil
}
func runAngelCrewmate(ctx context.Context, mailbox, state, notes string, watcher *crewmateWatcher, osInput ...bool) error {
	allow := len(osInput) > 0 && osInput[0]
	return runAngelCrewmateWithDisplay(ctx, mailbox, state, notes, watcher, allow, "", false)
}
func runAngelCrewmateWithDisplay(ctx context.Context, mailbox, state, notes string, watcher *crewmateWatcher, osInput bool, display string, allowUser bool) error {
	claude, err := newAngelCrewmateClaudeWithDisplay(mailbox, state, notes, osInput, display, allowUser)
	if err != nil {
		return err
	}
	captainClaude, err := newAngelCrewmateClaudeWithDisplay(mailbox, state, notes, false, display, allowUser)
	if err != nil {
		return err
	}
	captainClaude.statePath = filepath.Join(state, "crewmate", "claude-session-id-captain")
	return serveCrewmateSays(ctx, mailbox, claude, captainClaude, crewmatePollInterval, log.Printf, watcher)
}
