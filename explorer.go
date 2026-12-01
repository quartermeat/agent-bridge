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
	"sync"
	"syscall"
	"time"
)

const (
	explorerSummaryEvery  = 10 * time.Minute
	explorerProgressEvery = 2 * time.Minute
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
	// DangerUntil (unix seconds) keeps frontier travel away after a death.
	DangerUntil int64 `json:"danger_until,omitempty"`
}

func (c *explorerCell) dangerous() bool { return c.DangerUntil > time.Now().Unix() }

// waiting reports unexplored cells that are only temporarily closed by danger.
func (g explorerGrid) waiting() bool {
	for _, c := range g.Cells {
		if !c.Visited && !c.Blocked && c.dangerous() {
			return true
		}
	}
	return false
}

type explorerGrid struct {
	Home    explorerPoint            `json:"home"`
	CellM   float64                  `json:"cell_m"`
	RadiusM float64                  `json:"radius_m"`
	Cells   map[string]*explorerCell `json:"cells"`
}

type explorerConfig struct {
	Mailbox, StateDir, Notes, FoodKey, FoodItems, Mode        string
	CellM, RadiusM                                            float64
	OreWidenM                                                 float64
	OreWidenCells                                             int
	Minutes                                                   float64
	HarvestSeconds                                            int
	KeyHoldMS, ClickHoldMS, PlaceHoldMS, BaseCoreX, BaseCoreY int
	OSInput                                                   bool
	InputDisplay                                              string
	WMUnit                                                    string
	AllowUserDisplay                                          bool
	Home                                                      *explorerPoint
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
	config                     explorerConfig
	grid                       explorerGrid
	seenNames                  map[string]bool
	seenClasses                map[string]bool
	knownDeposits              map[string]bool
	deposits                   []explorerDeposit
	oreLastHitCell             int
	tried                      map[string]bool // routine targets already attempted this run
	noted                      map[string]bool // one-off notes already written
	actions                    map[string]int
	stops, stuckRun, newActors int
	hydration                  float64 // fraction of max, or -1 if unknown
	foodFailed, moving         bool
	landerExited               bool
	exitFails, eatFails        int
	eatBackoffUntil            time.Time
	died, observed             bool
	pending                    *explorerDeath // death still being recovered from
	lastRespawn                time.Time
	aliveAt                    int64 // unix time the player was last seen alive
	now                        func() time.Time
	nearby                     []explorerActor
	quests                     explorerQuests
	objective                  *explorerObjective // HUD quest, nil if unreadable
	questTitle                 string             // last title seen
	oresMined                  map[string]int     // by quest title
	questRetryAt               map[string]time.Time
	vitalsLow                  bool
	lastSummary, lastProgress  time.Time
	lastProgressLine           string
	failedMoves                int
	failedMoveStart            time.Time
	failedMoveOrigin           explorerPoint
	lastUnstuck                time.Time
	noEffectInput              int
	osInputCalls               int
	lastOSInputChecked         int
	control                    explorerControl
	lastRoutines               []explorerRoutineLog
	snapshotMu                 sync.Mutex
	snapshot                   explorerSnapshot
	skipControl                bool // hermetic mailbox tests do not need a listener

	call       func(context.Context, string, json.RawMessage, time.Duration) map[string]any
	input      func(context.Context, string, map[string]any) error
	refocus    func(context.Context) error
	screenshot func(context.Context) ([]byte, error)
	pause      func(context.Context, time.Duration) error
	jitter     func() float64
	logf       func(string, ...any)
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
	f.Float64Var(&cfg.OreWidenM, "ore-widen-m", 200, "Metres to widen the frontier after an ore scan drought")
	f.IntVar(&cfg.OreWidenCells, "ore-widen-cells", 8, "Unexplored cells without ore before widening the frontier")
	f.Float64Var(&cfg.Minutes, "minutes", 0, "Run duration in minutes (0 means until stopped)")
	f.StringVar(&cfg.Mode, "mode", "autonomous", "Explorer mode: autonomous or manual")
	f.StringVar(&cfg.FoodKey, "food-key", "4", "Hotbar key for food")
	f.StringVar(&cfg.FoodItems, "food-items", "Food,Bar,Chew,Fluid,Gel,Polifruit,Hydrobulb", "Comma-separated consumable name matches")
	f.IntVar(&cfg.HarvestSeconds, "harvest-seconds", 30, "Longest ore harvest in seconds (0 disables)")
	f.IntVar(&cfg.KeyHoldMS, "key-hold-ms", 700, "Private-display key hold in milliseconds")
	f.IntVar(&cfg.ClickHoldMS, "click-hold-ms", 500, "Private-display click hold in milliseconds")
	f.IntVar(&cfg.PlaceHoldMS, "place-hold-ms", 1200, "Base Core placement hold in milliseconds")
	f.IntVar(&cfg.BaseCoreX, "base-core-x", 440, "Base Core menu tile x at 1920x1080")
	f.IntVar(&cfg.BaseCoreY, "base-core-y", 300, "Base Core menu tile y at 1920x1080")
	f.BoolVar(&cfg.OSInput, "os-input", false, "Allow legacy OS keyboard and mouse input")
	f.StringVar(&cfg.InputDisplay, "input-display", "", "Private X display for OS input and screenshots")
	f.StringVar(&cfg.WMUnit, "wm-unit", "starrupture-display2-wm", "User window-manager unit for refocus (empty disables)")
	f.BoolVar(&cfg.AllowUserDisplay, "allow-user-display", false, "Allow OS input on the inherited display")
	home := f.String("home", "", "Grid origin x,y in metres (default: starting position)")
	if err := f.Parse(args); err != nil {
		return cfg, err
	}
	var displayErr error
	f.Visit(func(option *flag.Flag) {
		if option.Name == "input-display" && cfg.InputDisplay == "" && !cfg.AllowUserDisplay {
			displayErr = errors.New("refusing OS input on the user's display")
		}
	})
	if displayErr != nil {
		return cfg, displayErr
	}
	if f.NArg() != 0 || !finite(cfg.CellM) || !finite(cfg.RadiusM) || !finite(cfg.OreWidenM) || !finite(cfg.Minutes) ||
		cfg.CellM <= 0 || cfg.RadiusM < cfg.CellM || cfg.RadiusM > 10000 || cfg.RadiusM/cfg.CellM > 200 ||
		cfg.OreWidenM < cfg.CellM || cfg.OreWidenM > 1000 || cfg.OreWidenCells < 1 || cfg.OreWidenCells > 1000 ||
		cfg.Minutes < 0 || (cfg.Mode != "autonomous" && cfg.Mode != "manual") || cfg.HarvestSeconds < 0 || cfg.HarvestSeconds > 300 ||
		cfg.KeyHoldMS < 1 || cfg.KeyHoldMS > 3000 || cfg.ClickHoldMS < 1 || cfg.ClickHoldMS > 3000 || cfg.PlaceHoldMS < 1 || cfg.PlaceHoldMS > 3000 ||
		cfg.BaseCoreX < 0 || cfg.BaseCoreX >= 1920 || cfg.BaseCoreY < 0 || cfg.BaseCoreY >= 1080 {
		return cfg, errors.New("invalid explorer arguments")
	}
	if cfg.InputDisplay != "" {
		if _, err := captainInputDisplay(cfg.InputDisplay, cfg.AllowUserDisplay); err != nil {
			return cfg, err
		}
		cfg.OSInput = true
		harvestSet := false
		f.Visit(func(option *flag.Flag) {
			if option.Name == "harvest-seconds" {
				harvestSet = true
			}
		})
		if !harvestSet {
			cfg.HarvestSeconds = 60
		}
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
		if !c.Visited && !c.Blocked && !c.dangerous() {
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
	e := &explorer{config: cfg, seenNames: map[string]bool{}, seenClasses: map[string]bool{}, knownDeposits: map[string]bool{}, tried: map[string]bool{},
		oresMined: map[string]int{}, questRetryAt: map[string]time.Time{},
		noted: map[string]bool{}, actions: map[string]int{}, hydration: -1, jitter: rand.Float64, pause: crewmatePause, now: time.Now, logf: logf}
	e.call = func(ctx context.Context, name string, args json.RawMessage, timeout time.Duration) map[string]any {
		return mailboxCallGame(ctx, cfg.Mailbox, name, args, timeout)
	}
	frame := &captainFrame{}
	runner, _ := captainInputDisplay(cfg.InputDisplay, cfg.AllowUserDisplay)
	if runner == nil {
		runner = realCaptainCommand
	}
	e.screenshot = func(ctx context.Context) ([]byte, error) { return captainScreenshot(ctx, runner, frame) }
	e.input = func(ctx context.Context, name string, args map[string]any) error {
		e.osInputCalls++
		if cfg.InputDisplay != "" {
			if _, ok := args["hold_ms"]; !ok && (name == "key" || name == "click" || name == "click_at") {
				hold := cfg.ClickHoldMS
				if name == "key" {
					hold = cfg.KeyHoldMS
				}
				if hold == 0 {
					if name == "key" {
						hold = 700
					} else {
						hold = 500
					}
				}
				args["hold_ms"] = float64(hold)
			}
			if name == "click_scaled" || name == "move_scaled" {
				id, err := captainWindow(ctx, runner)
				if err != nil {
					return err
				}
				geometry, err := runner(ctx, nil, "xdotool", "getwindowgeometry", id)
				if err != nil {
					return err
				}
				var w, h int
				for _, line := range strings.Split(string(geometry), "\n") {
					if _, err := fmt.Sscanf(strings.TrimSpace(line), "Geometry: %dx%d", &w, &h); err == nil {
						break
					}
				}
				if w <= 0 || h <= 0 {
					return errors.New("invalid game window geometry")
				}
				f := &captainFrame{id: id, width: 1920, height: 1080, windowW: w, windowH: h}
				if name == "move_scaled" {
					return captainInput(ctx, runner, f, "move_mouse", args)
				}
				return captainInput(ctx, runner, f, "click_at", args)
			}
		}
		return captainInput(ctx, runner, frame, name, args)
	}
	if cfg.InputDisplay != "" && cfg.WMUnit != "" {
		e.refocus = func(ctx context.Context) error {
			id, err := captainWindow(ctx, runner)
			if err != nil {
				return err
			}
			return supervisorRefocus(ctx, cfg.WMUnit, id, runner, e.pause)
		}
	}
	e.control.mode = cfg.Mode
	if e.control.mode == "" {
		e.control.mode = "autonomous"
	}
	return e
}

// stopRequested reports an operator's stop file. While the user has locked input,
// the explorer stays running and paused despite the guard's stop file.
func (e *explorer) stopRequested() bool {
	exists := func() bool {
		_, err := os.Stat(filepath.Join(e.config.Mailbox, "captain.stop"))
		return err == nil
	}
	// Look again after the lock check: a concurrent resume removes both files.
	return exists() && !inputLocked() && exists()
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
	p, err := e.startLocation(ctx)
	if err != nil {
		return err
	}
	if err := e.loadGrid(p); err != nil {
		return err
	}
	e.publish()
	stopControl := func() {}
	if !e.skipControl {
		stopControl, err = e.startControl(ctx)
		if err != nil {
			return err
		}
	}
	e.lastSummary = time.Now()
	defer func() {
		stopControl()
		// An interrupted move_to keeps steering in game until it is stopped.
		if e.moving && ctx.Err() != nil {
			e.halt()
		}
		if err := e.summary(); err != nil {
			e.logf("explorer summary write failed")
		}
	}()
	for ctx.Err() == nil {
		if !e.control.autonomous() {
			if e.pause(ctx, 200*time.Millisecond) != nil {
				break
			}
			continue
		}
		e.control.workMu.Lock()
		ok, since := e.control.autonomousSince()
		if !ok {
			e.control.workMu.Unlock()
			continue
		}
		if e.control.takeResumed() {
			// The operator may have moved the player.
			e.exitFails, e.landerExited = 0, false
		}
		work, end := e.control.beginWork(ctx, since)
		// finish stops a move that a pause abandoned, then releases the work.
		finish := func() {
			if end() && e.moving {
				e.halt()
			}
			e.control.workMu.Unlock()
		}
		e.observed = false
		if !e.died && e.pending == nil {
			if p, err = e.stop(work, p); err != nil {
				finish()
				return err
			}
		}
		if work.Err() != nil { // paused or shutting down
			finish()
			continue
		}
		if e.died || e.pending != nil {
			out := e.runRoutine(work, "recover_from_death", nil, "explorer")
			finish()
			if !out.OK {
				wait := explorerRetry
				if out.Reason == errExplorerCancelled.Error() { // probably crew stop
					wait = explorerYield
				}
				if e.pause(ctx, wait) != nil {
					break
				}
			}
			continue
		}
		if !e.observed {
			// Without an observation the explorer may be dead or indoors.
			finish()
			continue
		}
		if !e.landerExited && e.indoor(p) {
			out := e.runRoutine(work, "exit_lander", nil, "explorer")
			finish()
			if !out.OK {
				if e.pause(ctx, explorerRetry) != nil {
					break
				}
			}
			continue
		}
		if len(e.grid.frontier(p, e.jitter)) == 0 {
			waiting := e.grid.waiting()
			finish()
			if waiting {
				if e.pause(ctx, explorerYield) != nil {
					break
				}
				continue
			}
			e.logf("explorer complete: %d cells", len(e.grid.Cells))
			return nil
		}
		out := e.runRoutine(work, "explore_frontier", map[string]any{"from": p}, "explorer")
		if work.Err() != nil {
			finish()
			continue
		}
		if !out.OK && out.Reason == "move unavailable" {
			finish()
			// The game did not answer, or something else cancelled the move.
			// Neither says anything about the cell, so leave the grid alone.
			wait := explorerRetry
			if out.Evidence["cancelled"] == true {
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
		if loc, locErr := e.playerLocation(work); locErr == nil {
			if e.recordFailedMove(out.OK, p, loc) {
				if e.config.InputDisplay == "" {
					e.noteOnce("unstuck-display", "actions-needed", "movement stuck; Unstuck requires a private input display")
				} else {
					unstuck := e.runRoutine(work, "unstuck", nil, "explorer")
					if !unstuck.OK {
						e.logf("explorer unstuck: %s", unstuck.Reason)
					}
				}
			}
		}
		e.progress()
		if time.Since(e.lastSummary) >= explorerSummaryEvery {
			if err := e.summary(); err != nil {
				finish()
				return err
			}
		}
		finish()
	}
	return nil
}

// stop observes the surroundings, runs any useful routine, and returns the
// player's location afterwards (the previous one if the game is unavailable).
func (e *explorer) stop(ctx context.Context, previous explorerPoint) (explorerPoint, error) {
	p, err := e.observe(ctx)
	if errors.Is(err, errExplorerDead) || e.died {
		e.died = true
		return previous, nil
	}
	if err != nil {
		if ctx.Err() == nil {
			e.logf("explorer observation failed")
			_ = e.pause(ctx, time.Second)
		}
		return previous, nil
	}
	e.observed = true
	if !e.landerExited && e.indoor(p) {
		return p, nil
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
	// respawn is not a movement action, but the lock covers it too.
	guarded := inputAction(name) || name == "respawn" || name == "hotbar_assign" || name == "hotbar_use" || name == "input_action" || name == "ui_take_all" || name == "ui_close"
	if guarded && inputLocked() {
		return nil, errInputLocked
	}
	// The mailbox writes a request before it looks at ctx, so check first.
	if guarded && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if args == nil {
		args = map[string]any{}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	var r map[string]any
	if guarded {
		r = inputGuardedAction(ctx, e.config.Mailbox, func(ctx context.Context) map[string]any { return e.call(ctx, name, b, timeout) })
		if inputLocked() {
			return nil, errInputLocked
		}
	} else {
		r = e.call(ctx, name, b, timeout)
	}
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
	if explorerIsDead(state) { // a dead player may have no location
		return state, explorerPoint{}, errExplorerDead
	}
	p, ok := explorerPointFrom(state["loc"], 100)
	if !ok {
		return nil, p, errors.New("player location unavailable")
	}
	e.died, e.aliveAt = false, time.Now().Unix()
	return state, p, nil
}

// startLocation is the player's position at startup. Without a saved grid or
// --home, a dead player is respawned first so that death does not set home.
func (e *explorer) startLocation(ctx context.Context) (explorerPoint, error) {
	for {
		p, err := e.playerLocation(ctx)
		if !errors.Is(err, errExplorerDead) {
			return p, err
		}
		e.died = true
		if _, statErr := os.Stat(e.gridPath()); statErr == nil || e.config.Home != nil {
			return p, nil
		}
		if e.control.autonomous() {
			state, err := e.tool(ctx, "player_state", nil, crewmateToolTimeout)
			if err == nil && explorerIsDead(state) {
				e.onDeath(state)
				if err := e.respawn(ctx); err != nil && ctx.Err() == nil {
					e.logf("explorer respawn failed")
				}
			}
		}
		if err := e.pause(ctx, explorerRetry); err != nil {
			return p, err
		}
	}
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
	if err := e.refreshObjective(ctx); err != nil && ctx.Err() == nil && !e.noted["objectives-unavailable"] {
		e.noted["objectives-unavailable"] = true
		e.logf("explorer objectives unavailable")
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
	return e.moveTimed(ctx, p, stopM, 30)
}

func (e *explorer) moveTimed(ctx context.Context, p explorerPoint, stopM, timeoutS float64) (explorerMove, error) {
	if inputLocked() {
		return explorerMove{}, errInputLocked
	}
	e.moving = true
	result, err := e.tool(ctx, "move_to", map[string]any{"x": p.X, "y": p.Y, "stop_m": stopM, "timeout_s": timeoutS, "sprint": true}, time.Duration(timeoutS+5)*time.Second)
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
		if json.Unmarshal(b, &g) != nil || len(g.Cells) == 0 || g.CellM != e.config.CellM || g.RadiusM < e.config.RadiusM {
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
	e.publish()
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
			Name  string          `json:"name"`
			Class string          `json:"class"`
			Kind  string          `json:"kind"`
			Loc   json.RawMessage `json:"loc"`
		}
		if json.Unmarshal(s.Bytes(), &row) == nil {
			if row.Name != "" {
				e.seenNames[row.Name] = true
			}
			if row.Class != "" {
				e.seenClasses[row.Class] = true
			}
			if (row.Kind == "titanium" || row.Kind == "wolfram") && row.Class == "" {
				if loc, ok := explorerPointFrom(row.Loc, 1); ok && finite(loc.X) && finite(loc.Y) && finite(loc.Z) {
					d := explorerDeposit{Kind: row.Kind, Loc: loc}
					key := depositKey(d)
					if !e.knownDeposits[key] {
						e.knownDeposits[key] = true
						e.deposits = append(e.deposits, d)
					}
				}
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
	line := fmt.Sprintf("explorer: cell %d/%d, %d new actors", e.visited(), len(e.grid.Cells), e.newActors)
	if line == e.lastProgressLine || !e.lastProgress.IsZero() && e.now().Sub(e.lastProgress) < explorerProgressEvery {
		return
	}
	if err := crewmateAppend(filepath.Join(e.config.Mailbox, "reply.jsonl"), map[string]any{"v": 1, "kind": "captain", "text": line}); err != nil {
		e.logf("explorer progress write failed")
		return
	}
	e.lastProgress, e.lastProgressLine = e.now(), line
	e.logf("%s", line)
}

func (e *explorer) recordFailedMove(ok bool, from, to explorerPoint) bool {
	if ok || explorerDistance(from, to) >= 1.5 {
		e.failedMoves, e.failedMoveStart = 0, time.Time{}
		return false
	}
	if e.failedMoves == 0 {
		e.failedMoveStart, e.failedMoveOrigin = e.now(), from
	}
	if explorerDistance(e.failedMoveOrigin, to) >= 1.5 {
		e.failedMoves, e.failedMoveStart = 0, time.Time{}
		return false
	}
	e.failedMoves++
	return e.failedMoves >= 6 && e.now().Sub(e.failedMoveStart) >= time.Minute &&
		(e.lastUnstuck.IsZero() || e.now().Sub(e.lastUnstuck) >= 10*time.Minute)
}

func (e *explorer) nextLeg(_ context.Context, _ explorerPoint, frontier []*explorerCell) explorerLeg {
	return explorerLeg{label: "nearest unexplored cell", cell: frontier[0], target: e.grid.point(frontier[0])}
}
