package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	explorerSummaryEvery  = 10 * time.Minute
	explorerProgressEvery = 30 * time.Second
	explorerRetry         = 5 * time.Second
	explorerYield         = 30 * time.Second
)

var errExplorerCancelled = errors.New("move cancelled")

// explorerPoint is a world location in metres.
type explorerPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

type explorerCell struct {
	X       int  `json:"x"`
	Y       int  `json:"y"`
	Visited bool `json:"visited,omitempty"`
	Blocked bool `json:"blocked,omitempty"`
}

type explorerGrid struct {
	Home    explorerPoint            `json:"home"`
	CellM   float64                  `json:"cell_m"`
	RadiusM float64                  `json:"radius_m"`
	Cells   map[string]*explorerCell `json:"cells"`
}

type explorerConfig struct {
	Mailbox, StateDir, Notes, FoodKey, LocalModel string
	CellM, RadiusM                                float64
	Minutes                                       float64
	HarvestSeconds                                int
	CrewmateEvery                                 time.Duration
	Home                                          *explorerPoint
}

// explorerActor is one nearby result, with its location converted to metres.
type explorerActor struct {
	Class, Name, Kind string
	Loc               explorerPoint
}

// explorerLeg is one movement choice. A nil cell is not a frontier cell, so its
// outcome does not change the grid.
type explorerLeg struct {
	label  string
	cell   *explorerCell
	target explorerPoint
}

type explorerMove struct {
	reached, located bool
	loc              explorerPoint
}

type explorer struct {
	config                                  explorerConfig
	grid                                    explorerGrid
	seenNames                               map[string]bool
	seenClasses                             map[string]bool
	tried                                   map[string]bool // routine targets already attempted this run
	noted                                   map[string]bool // one-off notes already written
	actions                                 map[string]int
	stops, stuckRun, newActors              int
	hydration                               float64 // fraction of max, or -1 if unknown
	foodFailed, moving                      bool
	nearby                                  []explorerActor
	quests                                  explorerQuests
	newObject                               *explorerActor
	lastSummary, lastCrewmate, lastProgress time.Time

	call   func(context.Context, string, json.RawMessage, time.Duration) map[string]any
	input  func(context.Context, string, map[string]any) error
	pause  func(context.Context, time.Duration) error
	ask    func(context.Context, string) map[string]any
	model  func(context.Context, string, string) (string, TokenUsage, error)
	jitter func() float64
	logf   func(string, ...any)
}

func explorerCommand(args []string) error {
	cfg, err := explorerArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return newExplorer(cfg, log.Printf).run(ctx)
}

func explorerArgs(args []string) (explorerConfig, error) {
	var cfg explorerConfig
	f := flag.NewFlagSet("explorer", flag.ContinueOnError)
	f.StringVar(&cfg.Mailbox, "mailbox", "", "Game mailbox directory")
	f.StringVar(&cfg.StateDir, "state-dir", "", "Bridge state directory")
	f.StringVar(&cfg.Notes, "notes", "", "Shared Captain notes file")
	f.Float64Var(&cfg.CellM, "cell-m", 40, "Grid cell size in metres")
	f.Float64Var(&cfg.RadiusM, "radius-m", 400, "Exploration radius in metres")
	f.Float64Var(&cfg.Minutes, "minutes", 0, "Run duration in minutes (0 means until stopped)")
	f.StringVar(&cfg.LocalModel, "local-model", "", "Optional Ollama model for choices")
	f.DurationVar(&cfg.CrewmateEvery, "crewmate-every", 0, "Minimum interval for cloud guidance, such as 15m (0 disables)")
	f.StringVar(&cfg.FoodKey, "food-key", "4", "Hotbar key for food")
	f.IntVar(&cfg.HarvestSeconds, "harvest-seconds", 30, "Longest ore harvest in seconds (0 disables)")
	home := f.String("home", "", "Grid origin x,y in metres (default: starting position)")
	if err := f.Parse(args); err != nil {
		return cfg, err
	}
	if f.NArg() != 0 || !finite(cfg.CellM) || !finite(cfg.RadiusM) || !finite(cfg.Minutes) ||
		cfg.CellM <= 0 || cfg.RadiusM < cfg.CellM || cfg.RadiusM > 10000 || cfg.RadiusM/cfg.CellM > 200 ||
		cfg.Minutes < 0 || cfg.CrewmateEvery < 0 || cfg.HarvestSeconds < 0 || cfg.HarvestSeconds > 300 {
		return cfg, errors.New("invalid explorer arguments")
	}
	if _, ok := captainKey(cfg.FoodKey); !ok {
		return cfg, errors.New("invalid food key")
	}
	if *home != "" {
		parts := strings.Split(*home, ",")
		if len(parts) != 2 {
			return cfg, errors.New("home must be x,y")
		}
		x, ex := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		y, ey := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		if ex != nil || ey != nil || !finite(x) || !finite(y) {
			return cfg, errors.New("home must be finite x,y")
		}
		cfg.Home = &explorerPoint{X: x, Y: y}
	}
	var err error
	if cfg.Mailbox == "" {
		if cfg.Mailbox, err = defaultCrewmateMailbox(); err != nil {
			return cfg, err
		}
	}
	if cfg.StateDir == "" {
		if cfg.StateDir, err = root(); err != nil {
			return cfg, err
		}
	}
	if cfg.Notes == "" {
		cfg.Notes = defaultCaptainNotes(cfg.StateDir)
	}
	return cfg, nil
}

func finite(v float64) bool           { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func explorerCellKey(x, y int) string { return fmt.Sprintf("%d,%d", x, y) }

func explorerDistance(a, b explorerPoint) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

func newExplorerGrid(home explorerPoint, cellM, radiusM float64) explorerGrid {
	g := explorerGrid{Home: home, CellM: cellM, RadiusM: radiusM, Cells: make(map[string]*explorerCell)}
	n := int(math.Ceil(radiusM / cellM))
	for x := -n; x <= n; x++ {
		for y := -n; y <= n; y++ {
			if math.Hypot(float64(x)*cellM, float64(y)*cellM) <= radiusM+1e-6 {
				g.Cells[explorerCellKey(x, y)] = &explorerCell{X: x, Y: y}
			}
		}
	}
	return g
}

// frontier lists unvisited, unblocked cells, nearest first. jitter (0..1) adds
// up to a quarter cell of randomness to each distance; nil keeps it stable.
func (g explorerGrid) frontier(p explorerPoint, jitter func() float64) []*explorerCell {
	type scored struct {
		cell *explorerCell
		key  string
		d    float64
	}
	var open []scored
	for key, c := range g.Cells {
		if !c.Visited && !c.Blocked {
			open = append(open, scored{c, key, explorerDistance(g.point(c), p)})
		}
	}
	slices.SortFunc(open, func(a, b scored) int { return strings.Compare(a.key, b.key) })
	if jitter != nil {
		for i := range open {
			open[i].d += jitter() * g.CellM / 4
		}
	}
	slices.SortStableFunc(open, func(a, b scored) int {
		switch {
		case a.d < b.d:
			return -1
		case a.d > b.d:
			return 1
		}
		return 0
	})
	cells := make([]*explorerCell, len(open))
	for i := range open {
		cells[i] = open[i].cell
	}
	return cells
}

func (g explorerGrid) point(c *explorerCell) explorerPoint {
	return explorerPoint{X: g.Home.X + float64(c.X)*g.CellM, Y: g.Home.Y + float64(c.Y)*g.CellM}
}

func (g explorerGrid) closest(p explorerPoint) string {
	x := int(math.Round((p.X - g.Home.X) / g.CellM))
	y := int(math.Round((p.Y - g.Home.Y) / g.CellM))
	return explorerCellKey(x, y)
}

func newExplorer(cfg explorerConfig, logf func(string, ...any)) *explorer {
	e := &explorer{config: cfg, seenNames: map[string]bool{}, seenClasses: map[string]bool{}, tried: map[string]bool{},
		noted: map[string]bool{}, actions: map[string]int{}, hydration: -1, jitter: rand.Float64, pause: crewmatePause, logf: logf}
	e.call = func(ctx context.Context, name string, args json.RawMessage, timeout time.Duration) map[string]any {
		return mailboxCallGame(ctx, cfg.Mailbox, name, args, timeout)
	}
	frame := &captainFrame{}
	e.input = func(ctx context.Context, name string, args map[string]any) error {
		return captainInput(ctx, realCaptainCommand, frame, name, args)
	}
	e.ask = func(ctx context.Context, q string) map[string]any { return captainAskCrewmate(ctx, cfg.Mailbox, q) }
	e.model = func(ctx context.Context, system, prompt string) (string, TokenUsage, error) {
		base, err := ollamaBase()
		if err != nil {
			return "", TokenUsage{}, err
		}
		answer, usage, _, _, err := ollamaCompletion(ctx, base, cfg.LocalModel, system, prompt)
		return answer, usage, err
	}
	return e
}

func (e *explorer) stopRequested() bool {
	_, err := os.Stat(filepath.Join(e.config.Mailbox, "captain.stop"))
	return err == nil
}

func (e *explorer) run(parent context.Context) error {
	if e.stopRequested() {
		e.logf("explorer stop file found")
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	if e.config.Minutes > 0 {
		ctx, cancel = context.WithTimeout(parent, time.Duration(e.config.Minutes*float64(time.Minute)))
	}
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		ticker := time.NewTicker(crewmatePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if e.stopRequested() {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-watchDone }()
	err := e.explore(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func (e *explorer) explore(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Join(e.config.StateDir, "explorer"), 0700); err != nil {
		return err
	}
	if err := e.loadMap(); err != nil {
		return err
	}
	p, err := e.playerLocation(ctx)
	if err != nil {
		return err
	}
	if err := e.loadGrid(p); err != nil {
		return err
	}
	e.lastSummary = time.Now()
	defer func() {
		// An interrupted move_to keeps steering in game until it is stopped.
		if e.moving && ctx.Err() != nil {
			e.halt()
		}
		if err := e.summary(); err != nil {
			e.logf("explorer summary write failed")
		}
	}()
	for ctx.Err() == nil {
		if p, err = e.stop(ctx, p); err != nil {
			return err
		}
		if ctx.Err() != nil {
			break
		}
		frontier := e.grid.frontier(p, e.jitter)
		if len(frontier) == 0 {
			e.logf("explorer complete: %d cells", len(e.grid.Cells))
			return nil
		}
		leg := e.nextLeg(ctx, p, frontier)
		reached, err := e.travel(ctx, p, leg)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			// The game did not answer, or something else cancelled the move.
			// Neither says anything about the cell, so leave the grid alone.
			wait := explorerRetry
			if errors.Is(err, errExplorerCancelled) {
				// Probably a human taking over (crew stop); stay out of the way.
				wait = explorerYield
				e.logf("explorer move cancelled in game; yielding")
			} else {
				e.logf("explorer move unavailable; retrying")
			}
			if e.pause(ctx, wait) != nil {
				break
			}
			continue
		}
		if leg.cell != nil {
			if reached {
				leg.cell.Visited = true
			} else {
				leg.cell.Blocked = true
				e.actions["blocked cell"]++
			}
			if err := e.saveGrid(); err != nil {
				return err
			}
		}
		e.progress()
		if time.Since(e.lastSummary) >= explorerSummaryEvery {
			if err := e.summary(); err != nil {
				return err
			}
		}
		e.guidance(ctx)
	}
	return nil
}

// stop observes the surroundings, runs any useful routine, and returns the
// player's location afterwards (the previous one if the game is unavailable).
func (e *explorer) stop(ctx context.Context, previous explorerPoint) (explorerPoint, error) {
	p, err := e.observe(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.logf("explorer observation failed")
			_ = e.pause(ctx, time.Second)
		}
		return previous, nil
	}
	if e.opportunistic(ctx, p) && ctx.Err() == nil {
		if moved, err := e.playerLocation(ctx); err == nil {
			p = moved
		}
	}
	return p, nil
}

// travel moves to a leg's target. After a stuck or timed-out move it tries one
// sideways detour and then the target again.
func (e *explorer) travel(ctx context.Context, from explorerPoint, leg explorerLeg) (bool, error) {
	first, err := e.move(ctx, leg.target, 2)
	if err != nil || first.reached {
		if err == nil {
			e.stuckRun = 0
		}
		return first.reached, err
	}
	e.stuck(from, first)
	at := from
	if first.located {
		at = first.loc
	}
	sign := 1.0
	if cell := leg.cell; cell != nil && (cell.X+cell.Y)&1 != 0 {
		sign = -1
	}
	detour, err := e.move(ctx, explorerDetour(at, leg.target, e.grid.CellM, sign), 2)
	if err != nil {
		return false, err
	}
	if !detour.reached {
		e.stuck(at, detour)
		return false, nil
	}
	retry, err := e.move(ctx, leg.target, 2)
	if err != nil {
		return false, err
	}
	if retry.reached {
		e.stuckRun = 0
		return true, nil
	}
	e.stuck(detour.loc, retry)
	return false, nil
}

// stuck records a failed move and what the explorer seemed to be missing.
func (e *explorer) stuck(from explorerPoint, m explorerMove) {
	e.stuckRun++
	e.actions["stuck"]++
	if m.located {
		if dz := m.loc.Z - from.Z; dz > 3 {
			e.actions["stuck at height"]++
		} else if dz < -3 {
			e.actions["cliff or drop"]++
		}
	}
	for _, a := range e.nearby {
		if strings.Contains(strings.ToLower(a.Name+" "+a.Class), "water") {
			e.actions["water crossing"]++
			break
		}
	}
}

// explorerDetour is a point one cell to the side (±90°) of the heading.
func explorerDetour(from, target explorerPoint, cellM, sign float64) explorerPoint {
	dx, dy := target.X-from.X, target.Y-from.Y
	length := math.Hypot(dx, dy)
	if length < 1 {
		dx, dy, length = cellM, 0, cellM
	}
	return explorerPoint{X: from.X - sign*dy/length*cellM, Y: from.Y + sign*dx/length*cellM}
}

func (e *explorer) tool(ctx context.Context, name string, args any, timeout time.Duration) (map[string]json.RawMessage, error) {
	if args == nil {
		args = map[string]any{}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	r := e.call(ctx, name, b, timeout)
	s, ok := explorerText(r)
	if bad, _ := r["isError"].(bool); bad {
		return nil, errors.New(s)
	}
	if !ok {
		return nil, errors.New("invalid tool result")
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &obj) != nil || obj == nil {
		return nil, errors.New("invalid game JSON")
	}
	return obj, nil
}

func explorerText(r map[string]any) (string, bool) {
	items, ok := r["content"].([]any)
	if !ok || len(items) == 0 {
		return "", false
	}
	item, ok := items[0].(map[string]string)
	if !ok {
		return "", false
	}
	s, ok := item["text"]
	return s, ok
}

// explorerPointFrom reads {x,y,z} divided by scale. player_state and nearby use
// Unreal centimetres (scale 100); action results are already metres (scale 1).
func explorerPointFrom(raw json.RawMessage, scale float64) (explorerPoint, bool) {
	var v struct{ X, Y, Z *float64 }
	if json.Unmarshal(raw, &v) != nil || v.X == nil || v.Y == nil {
		return explorerPoint{}, false
	}
	p := explorerPoint{X: *v.X / scale, Y: *v.Y / scale}
	if v.Z != nil {
		p.Z = *v.Z / scale
	}
	return p, true
}

func (e *explorer) playerState(ctx context.Context) (map[string]json.RawMessage, explorerPoint, error) {
	state, err := e.tool(ctx, "player_state", nil, crewmateToolTimeout)
	if err != nil {
		return nil, explorerPoint{}, err
	}
	p, ok := explorerPointFrom(state["loc"], 100)
	if !ok {
		return nil, p, errors.New("player location unavailable")
	}
	return state, p, nil
}

func (e *explorer) playerLocation(ctx context.Context) (explorerPoint, error) {
	_, p, err := e.playerState(ctx)
	return p, err
}

func (e *explorer) observe(ctx context.Context) (explorerPoint, error) {
	e.nearby = nil
	state, p, err := e.playerState(ctx)
	if err != nil {
		return p, err
	}
	if err := e.survival(ctx, state); err != nil && ctx.Err() == nil {
		e.logf("explorer survival reflex failed")
	}
	result, err := e.tool(ctx, "nearby", map[string]any{"radius_m": 60, "limit": 40}, crewmateToolTimeout)
	if err != nil {
		return p, err
	}
	if e.nearby, err = explorerActors(result); err != nil {
		return p, err
	}
	if err := e.recordActors(e.nearby); err != nil {
		e.logf("explorer map write failed")
	}
	e.stops++
	if e.stops == 1 || e.stops%5 == 0 {
		if err := e.refreshQuests(ctx); err != nil && ctx.Err() == nil {
			e.logf("explorer quests unavailable")
		}
	}
	return p, nil
}

func explorerActors(result map[string]json.RawMessage) ([]explorerActor, error) {
	var rows []struct {
		Class string          `json:"class"`
		Name  string          `json:"name"`
		Kind  string          `json:"kind"`
		Loc   json.RawMessage `json:"loc"`
	}
	if err := json.Unmarshal(result["actors"], &rows); err != nil {
		return nil, errors.New("invalid nearby actors")
	}
	var actors []explorerActor
	for _, r := range rows {
		if loc, ok := explorerPointFrom(r.Loc, 100); ok && r.Name != "" {
			actors = append(actors, explorerActor{Class: r.Class, Name: r.Name, Kind: r.Kind, Loc: loc})
		}
	}
	return actors, nil
}

// move runs one sprinting move_to. An error means the move says nothing about
// whether the target is reachable.
func (e *explorer) move(ctx context.Context, p explorerPoint, stopM float64) (explorerMove, error) {
	e.moving = true
	result, err := e.tool(ctx, "move_to", map[string]any{"x": p.X, "y": p.Y, "stop_m": stopM, "timeout_s": 30, "sprint": true}, 35*time.Second)
	if ctx.Err() != nil {
		return explorerMove{}, ctx.Err()
	}
	if err != nil {
		e.halt()
		return explorerMove{}, err
	}
	e.moving = false
	var status struct {
		Reached   bool `json:"reached"`
		Stuck     bool `json:"stuck"`
		Cancelled bool `json:"cancelled"`
	}
	b, _ := json.Marshal(result)
	if err := json.Unmarshal(b, &status); err != nil {
		return explorerMove{}, errors.New("invalid move result")
	}
	if status.Cancelled {
		return explorerMove{}, errExplorerCancelled
	}
	m := explorerMove{reached: status.Reached && !status.Stuck}
	m.loc, m.located = explorerPointFrom(result["loc"], 1)
	return m, nil
}

// halt asks the game to stop moving, even after the run context has ended.
func (e *explorer) halt() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := e.tool(ctx, "stop", nil, 2*time.Second); err != nil {
		e.logf("explorer game stop failed")
		return
	}
	e.moving = false
}

func (e *explorer) gridPath() string {
	return filepath.Join(e.config.StateDir, "explorer", "grid.json")
}

func (e *explorer) mapPath() string { return filepath.Join(e.config.StateDir, "explorer", "map.jsonl") }

func (e *explorer) loadGrid(current explorerPoint) error {
	b, err := os.ReadFile(e.gridPath())
	if err == nil {
		var g explorerGrid
		if json.Unmarshal(b, &g) != nil || len(g.Cells) == 0 || g.CellM != e.config.CellM || g.RadiusM != e.config.RadiusM {
			return errors.New("incompatible explorer grid; use matching cell-m and radius-m or a new state directory")
		}
		for _, c := range g.Cells {
			if c == nil {
				return errors.New("invalid explorer grid cell")
			}
		}
		if e.config.Home != nil && (g.Home.X != e.config.Home.X || g.Home.Y != e.config.Home.Y) {
			return errors.New("explorer home differs from persisted grid")
		}
		e.grid = g
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	home := current
	if e.config.Home != nil {
		home = *e.config.Home
	}
	e.grid = newExplorerGrid(home, e.config.CellM, e.config.RadiusM)
	return e.saveGrid()
}

func (e *explorer) saveGrid() error {
	b, err := json.MarshalIndent(e.grid, "", "  ")
	if err != nil {
		return err
	}
	tmp := e.gridPath() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, e.gridPath())
}

func (e *explorer) loadMap() error {
	f, err := os.Open(e.mapPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for s.Scan() {
		var row struct {
			Name  string `json:"name"`
			Class string `json:"class"`
		}
		if json.Unmarshal(s.Bytes(), &row) == nil {
			if row.Name != "" {
				e.seenNames[row.Name] = true
			}
			if row.Class != "" {
				e.seenClasses[row.Class] = true
			}
		}
	}
	return s.Err()
}

// explorerAppend appends to a permanent file. Unlike crewmateAppend, which is
// for mailbox files, it never rotates.
func explorerAppend(path string, line []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Close())
}

func (e *explorer) recordActors(actors []explorerActor) error {
	for _, a := range actors {
		if e.seenNames[a.Name] {
			continue
		}
		b, err := json.Marshal(map[string]any{"t": time.Now().Unix(), "class": a.Class, "name": a.Name, "kind": a.Kind, "loc": a.Loc})
		if err != nil {
			return err
		}
		if err := explorerAppend(e.mapPath(), b); err != nil {
			return err
		}
		e.seenNames[a.Name] = true
		e.newActors++
		if a.Kind == "interactable" && !explorerIsPlant(a) {
			e.actions["unknown interactable"]++
		}
		if a.Class == "" || e.seenClasses[a.Class] {
			continue
		}
		e.seenClasses[a.Class] = true
		object := a
		e.newObject = &object
		if err := e.note("discovery", fmt.Sprintf("%s (%s) at %.1f,%.1f,%.1f m near cell %s", a.Class, a.Kind, a.Loc.X, a.Loc.Y, a.Loc.Z, e.grid.closest(a.Loc))); err != nil {
			return err
		}
	}
	return nil
}

func (e *explorer) note(kind, value string) error {
	value = strings.ReplaceAll(strings.ReplaceAll(value, "\r", " "), "\n", " ")
	if len(value) > 4000 {
		value = strings.ToValidUTF8(value[:4000], "")
	}
	return explorerAppend(e.config.Notes, fmt.Appendf(nil, "- %s [%s] %s", time.Now().Format(time.RFC3339), kind, value))
}

// noteOnce writes a note the first time its key comes up in this run.
func (e *explorer) noteOnce(key, kind, value string) {
	if e.noted[key] {
		return
	}
	if err := e.note(kind, value); err != nil {
		e.logf("explorer note write failed")
		return
	}
	e.noted[key] = true
}

func (e *explorer) gaps() string {
	var parts []string
	for k, n := range e.actions {
		parts = append(parts, fmt.Sprintf("%s=%d", k, n))
	}
	if len(parts) == 0 {
		return "none yet"
	}
	slices.Sort(parts)
	return strings.Join(parts, "; ")
}

func (e *explorer) summary() error {
	e.lastSummary = time.Now()
	return e.note("actions-needed", e.gaps())
}

func (e *explorer) guidance(ctx context.Context) {
	if e.config.CrewmateEvery == 0 || !e.lastCrewmate.IsZero() && time.Since(e.lastCrewmate) < e.config.CrewmateEvery {
		return
	}
	e.lastCrewmate = time.Now()
	q := fmt.Sprintf("Explorer visited %d/%d cells and found %d new actors. Action gaps: %s. What should I prioritize next? Reply briefly.", e.visited(), len(e.grid.Cells), e.newActors, e.gaps())
	c, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	r := e.ask(c, q)
	s, ok := explorerText(r)
	if bad, _ := r["isError"].(bool); bad || !ok {
		e.logf("explorer crewmate guidance unavailable")
		return
	}
	if err := e.note("guidance", s); err != nil {
		e.logf("explorer note write failed")
	}
}

func (e *explorer) visited() int {
	n := 0
	for _, c := range e.grid.Cells {
		if c.Visited {
			n++
		}
	}
	return n
}

func (e *explorer) progress() {
	if !e.lastProgress.IsZero() && time.Since(e.lastProgress) < explorerProgressEvery {
		return
	}
	e.lastProgress = time.Now()
	line := fmt.Sprintf("explorer: cell %d/%d, %d new actors", e.visited(), len(e.grid.Cells), e.newActors)
	if err := crewmateAppend(filepath.Join(e.config.Mailbox, "reply.jsonl"), map[string]any{"v": 1, "kind": "captain", "text": line}); err != nil {
		e.logf("explorer progress write failed")
	}
	e.logf("%s", line)
}

// explorerChoice accepts exactly one digit in 1..count; anything else means 1,
// the deterministic choice.
func explorerChoice(answer string, count int) int {
	answer = strings.TrimSpace(answer)
	if len(answer) != 1 || answer[0] < '1' || int(answer[0]-'0') > count {
		return 1
	}
	return int(answer[0] - '0')
}

// nextLeg picks the nearest frontier cell. With a local model, being stuck
// twice in a row or finding a new kind of object lets the model choose instead.
func (e *explorer) nextLeg(ctx context.Context, from explorerPoint, frontier []*explorerCell) explorerLeg {
	object := e.newObject
	e.newObject = nil
	fallback := explorerLeg{label: "nearest unexplored cell", cell: frontier[0], target: e.grid.point(frontier[0])}
	var reasons []string
	if e.stuckRun >= 2 {
		reasons = append(reasons, "stuck twice in a row")
	}
	if object != nil {
		reasons = append(reasons, "new object "+object.Class+" ("+object.Kind+")")
	}
	if e.config.LocalModel == "" || len(reasons) == 0 {
		return fallback
	}
	e.stuckRun = 0
	options := []explorerLeg{fallback}
	for _, cell := range frontier[1:min(len(frontier), 3)] {
		options = append(options, explorerLeg{label: "another unexplored cell", cell: cell, target: e.grid.point(cell)})
	}
	options = append(options, explorerLeg{label: "return home", target: e.grid.Home})
	if object != nil && object.Kind != "enemy" {
		options = append(options, explorerLeg{label: "approach the new object", target: object.Loc})
	}
	return e.choose(ctx, strings.Join(reasons, "; "), from, options)
}

func (e *explorer) choose(ctx context.Context, reason string, from explorerPoint, options []explorerLeg) explorerLeg {
	var b strings.Builder
	fmt.Fprintf(&b, "Situation: %s. Position %.0f,%.0f m. Gaps: %s.\n", reason, from.X, from.Y, e.gaps())
	for i, o := range options {
		fmt.Fprintf(&b, "%d. %s at %.0f,%.0f (%.0f m away)\n", i+1, o.label, o.target.X, o.target.Y, explorerDistance(from, o.target))
	}
	b.WriteString("Reply with one number only.")
	c, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	answer, usage, err := e.model(c, "You pick the next move for a game explorer. Output one number only.", b.String())
	e.logf("explorer local model tokens input=%d output=%d", usage.Input, usage.Output)
	if err != nil {
		e.logf("explorer local model unavailable")
		return options[0]
	}
	return options[explorerChoice(answer, len(options))-1]
}
