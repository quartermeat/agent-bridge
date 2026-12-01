package main

// Death → respawn → exit → recover workflow (recover_from_death).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	explorerRespawnEvery    = 10 * time.Second
	explorerRespawnTimeout  = 30 * time.Second // the mod waits up to 20 s
	explorerAlivePolls      = 5
	explorerAlivePollWait   = 2 * time.Second
	explorerDangerFor       = 20 * time.Minute
	explorerDeathDropM      = 50.0
	explorerRecoverAttempts = 5
	explorerStateMaxAge     = 10 * time.Second
)

var (
	errExplorerDead        = errors.New("explorer died")
	errExplorerInterrupted = errors.New("interrupted by operator")
)

// explorerDeath is a death still being recovered from.
type explorerDeath struct {
	t              float64 // the mod's death time, or 0 without a record
	loc            explorerPoint
	hasLoc         bool
	cause          string
	respawned      bool
	dangerPending  bool
	failedAttempts int
}

func init() {
	// Added here because the routine runs exit_lander through the registry, which
	// would otherwise be an initialization cycle.
	explorerRoutines = append(explorerRoutines, Routine{"recover_from_death", "Respawn at the lander, leave it, and collect dropped items.",
		func(ctx context.Context, e *explorer, _ map[string]any) RoutineResult { return e.recoverFromDeath(ctx) }})
}

func explorerIsDead(state map[string]json.RawMessage) bool {
	for _, key := range []string{"dead", "respawn_screen"} {
		var v bool
		if json.Unmarshal(state[key], &v) == nil && v {
			return true
		}
	}
	return false
}

// snapshotDead reports a death in a state.json snapshot that is both recent and
// newer than the last time the player was seen alive.
func (e *explorer) snapshotDead(aliveAt int64) bool {
	b, err := os.ReadFile(filepath.Join(e.config.Mailbox, "state.json"))
	if err != nil {
		return false
	}
	var state struct {
		T             float64 `json:"t"`
		Dead          bool    `json:"dead"`
		RespawnScreen bool    `json:"respawn_screen"`
	}
	if json.Unmarshal(b, &state) != nil || !state.Dead && !state.RespawnScreen {
		return false
	}
	return int64(state.T) > aliveAt && time.Since(time.Unix(int64(state.T), 0)) < explorerStateMaxAge
}

// watchDeath cancels the returned context when state.json reports a death. The
// returned function ends the watch and reports whether that happened.
func (e *explorer) watchDeath(parent context.Context) (context.Context, func() bool) {
	ctx, cancel := context.WithCancelCause(parent)
	aliveAt := e.aliveAt
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(crewmatePollInterval)
		defer ticker.Stop()
		for {
			if e.snapshotDead(aliveAt) {
				cancel(errExplorerDead)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return ctx, func() bool {
		cancel(nil)
		<-done
		return errors.Is(context.Cause(ctx), errExplorerDead)
	}
}

// onDeath starts recovery for a newly seen death and writes its [death] note.
func (e *explorer) onDeath(state map[string]json.RawMessage) {
	e.landerExited = false
	var record struct {
		T            float64         `json:"t"`
		Loc          json.RawMessage `json:"loc"`
		LocM         json.RawMessage `json:"loc_m"`
		LastVitals   json.RawMessage `json:"last_vitals"`
		NearestEnemy *struct {
			Class    string  `json:"class"`
			Distance float64 `json:"distance_m"`
		} `json:"nearest_enemy"`
		LikelyCause string `json:"likely_cause"`
	}
	_ = json.Unmarshal(state["death"], &record) // a missing record leaves it empty
	if d := e.pending; d != nil && (record.T != 0 && record.T == d.t || record.T == 0 && !d.respawned) {
		d.respawned = false
		return
	}
	d := &explorerDeath{t: record.T, cause: record.LikelyCause}
	if d.cause == "" {
		d.cause = "unknown"
	}
	if d.loc, d.hasLoc = explorerPointFrom(record.LocM, 1); !d.hasLoc {
		d.loc, d.hasLoc = explorerPointFrom(record.Loc, 100)
	}
	d.dangerPending = d.hasLoc && d.cause == "enemy"
	e.pending = d

	where := "unknown"
	if d.hasLoc {
		where = fmt.Sprintf("%.1f,%.1f,%.1f m", d.loc.X, d.loc.Y, d.loc.Z)
	}
	var vitals map[string]any
	_ = json.Unmarshal(record.LastVitals, &vitals)
	var parts []string
	for name, value := range vitals {
		parts = append(parts, fmt.Sprintf("%s=%v", name, value))
	}
	slices.Sort(parts)
	last := "unknown"
	if len(parts) > 0 {
		last = strings.Join(parts, " ")
	}
	enemy := "none recorded"
	if n := record.NearestEnemy; n != nil {
		enemy = fmt.Sprintf("%s at %.1f m", n.Class, n.Distance)
	}
	e.actions["death"]++
	if err := e.note("death", fmt.Sprintf("loc %s; likely_cause %s; last vitals %s; nearest enemy %s", where, d.cause, last, enemy)); err != nil {
		e.logf("explorer note write failed")
	}
}

// markDanger closes the death cell and its neighbours to frontier travel.
func (e *explorer) markDanger() {
	d := e.pending
	if d == nil || !d.dangerPending || len(e.grid.Cells) == 0 {
		return
	}
	d.dangerPending = false
	x := int(math.Round((d.loc.X - e.grid.Home.X) / e.grid.CellM))
	y := int(math.Round((d.loc.Y - e.grid.Home.Y) / e.grid.CellM))
	until := e.now().Add(explorerDangerFor).Unix()
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			if c := e.grid.Cells[explorerCellKey(x+dx, y+dy)]; c != nil {
				c.DangerUntil = until
			}
		}
	}
	if err := e.saveGrid(); err != nil {
		e.logf("explorer grid write failed")
	}
}

// respawn selects the lander respawn, at most once per 10 s, and waits for the
// pawn. The game's answer is advisory: only a live player_state counts.
func (e *explorer) respawn(ctx context.Context) error {
	if !e.lastRespawn.IsZero() {
		if wait := explorerRespawnEvery - e.now().Sub(e.lastRespawn); wait > 0 {
			if err := e.pause(ctx, wait); err != nil {
				return err
			}
		}
	}
	if inputLocked() {
		return errInputLocked
	}
	e.lastRespawn = e.now()
	_, respawnErr := e.tool(ctx, "respawn", map[string]any{"point": "lander"}, explorerRespawnTimeout)
	if errors.Is(respawnErr, errInputLocked) {
		return respawnErr
	}
	for poll := range explorerAlivePolls {
		if poll > 0 {
			if err := e.pause(ctx, explorerAlivePollWait); err != nil {
				return err
			}
		}
		if _, _, err := e.playerState(ctx); err == nil {
			if e.pending != nil {
				e.pending.respawned = true
			}
			return nil
		}
	}
	if respawnErr != nil {
		return fmt.Errorf("respawn failed: %w", respawnErr)
	}
	return errors.New("respawn not confirmed")
}

func (e *explorer) unstuck(ctx context.Context) RoutineResult {
	if e.config.InputDisplay == "" || !e.config.OSInput {
		return RoutineResult{Reason: "unstuck requires a private input display"}
	}
	if inputLocked() {
		return RoutineResult{Reason: inputLockMessage}
	}
	if !e.lastUnstuck.IsZero() && e.now().Sub(e.lastUnstuck) < 10*time.Minute {
		return RoutineResult{Reason: "unstuck cooldown active"}
	}
	e.lastUnstuck = e.now()
	e.failedMoves, e.failedMoveStart = 0, time.Time{}
	if err := e.note("actions-needed", "movement stuck; using in-game Unstuck respawn"); err != nil {
		e.logf("explorer unstuck note: %v", err)
	}
	if err := e.input(ctx, "key", map[string]any{"key": "escape", "hold_ms": float64(700)}); err != nil {
		return routineError(err)
	}
	if err := e.pause(ctx, time.Second); err != nil {
		return routineError(err)
	}
	for _, click := range [][2]float64{{304, 912}, {853, 882}} {
		if err := e.input(ctx, "click_scaled", map[string]any{"x": click[0], "y": click[1], "button": float64(1), "hold_ms": float64(500)}); err != nil {
			return routineError(err)
		}
		if err := e.pause(ctx, time.Second); err != nil {
			return routineError(err)
		}
	}
	if state, err := e.tool(ctx, "player_state", nil, crewmateToolTimeout); err == nil && explorerIsDead(state) {
		e.onDeath(state)
	}
	if err := e.respawn(ctx); err != nil {
		return routineError(err)
	}
	e.landerExited = false
	return RoutineResult{OK: true, Reason: "respawned at lander"}
}

func (e *explorer) recoverFromDeath(ctx context.Context) RoutineResult {
	generation := e.control.currentGeneration()
	state, err := e.tool(ctx, "player_state", nil, crewmateToolTimeout)
	if err != nil {
		return routineError(err)
	}
	if explorerIsDead(state) {
		e.died = true
		if e.moving {
			e.halt()
		}
		e.onDeath(state)
		e.markDanger()
		if err := e.respawn(ctx); err != nil {
			return routineError(err)
		}
	} else {
		if _, _, err := e.playerState(ctx); err != nil {
			return routineError(err)
		}
		if e.pending == nil {
			return RoutineResult{OK: true, Reason: "not dead"}
		}
		e.pending.respawned = true
	}
	e.markDanger()

	watched, endWatch := e.watchDeath(ctx)
	result := e.recoverAlive(watched, generation)
	if died := endWatch(); died || result.Reason == errExplorerDead.Error() {
		e.died = true
		if e.moving {
			e.halt()
		}
		return RoutineResult{Reason: errExplorerDead.Error()}
	}
	return result
}

// recoverAlive leaves the lander, returns to the death site and collects drops.
// e.pending stays set while another attempt is worthwhile.
func (e *explorer) recoverAlive(ctx context.Context, generation uint64) RoutineResult {
	d := e.pending
	inside := d.hasLoc && !e.landerExited && e.nearLander(ctx, d.loc)
	earlyCollected, earlyFound := 0, 0
	if inside {
		collected, found, err := e.collectDrops(ctx, d, generation)
		if err != nil {
			return e.recoverRetry(ctx, generation, err)
		}
		earlyCollected, earlyFound = collected, found
	}
	if !e.landerExited {
		if out := e.runRoutine(ctx, "exit_lander", nil, "explorer"); !out.OK {
			if out.Reason == errExplorerDead.Error() {
				return out
			}
			return RoutineResult{Reason: "exit_lander failed", Evidence: map[string]any{"exit": out.Reason}}
		}
	}
	if inside {
		e.pending = nil
		return RoutineResult{OK: true, Reason: "recovered", Evidence: map[string]any{"drops": earlyFound, "pressed": earlyCollected}}
	}
	if !d.hasLoc {
		e.pending = nil
		e.deathNote("actions-needed", "respawned, but the death location is unknown; dropped items not recovered")
		return RoutineResult{OK: true, Reason: "respawned; death location unknown"}
	}
	reached, err := e.walkTo(ctx, d.loc, 2, 3, generation)
	if err != nil {
		return e.recoverRetry(ctx, generation, err)
	}
	if !reached {
		e.pending = nil
		e.deathNote("actions-needed", fmt.Sprintf("could not reach the death site at %.1f,%.1f m; dropped items not recovered", d.loc.X, d.loc.Y))
		return RoutineResult{Reason: "death site unreachable"}
	}
	collected, found, err := e.collectDrops(ctx, d, generation)
	if err != nil {
		return e.recoverRetry(ctx, generation, err)
	}
	e.pending = nil
	return RoutineResult{OK: true, Reason: "recovered", Evidence: map[string]any{"drops": found, "pressed": collected}}
}

// recoverRetry keeps the recovery for another attempt, up to a limit. Locks,
// operator interruptions, in-game cancels and new deaths do not count against it.
func (e *explorer) recoverRetry(ctx context.Context, generation uint64, err error) RoutineResult {
	if ctx.Err() != nil || inputLocked() || errors.Is(err, errExplorerDead) || errors.Is(err, errExplorerCancelled) || e.control.currentGeneration() != generation {
		return routineError(err)
	}
	if e.pending.failedAttempts++; e.pending.failedAttempts >= explorerRecoverAttempts {
		e.pending = nil
		e.deathNote("actions-needed", fmt.Sprintf("gave up after %d attempts: %v", explorerRecoverAttempts, err))
	}
	return routineError(err)
}

func (e *explorer) deathNote(kind, value string) {
	if err := e.note(kind, "death recovery: "+value); err != nil {
		e.logf("explorer note write failed")
	}
}

// collectDrops walks to each death drop and takes everything from its storage UI.
func (e *explorer) collectDrops(ctx context.Context, d *explorerDeath, generation uint64) (int, int, error) {
	result, err := e.tool(ctx, "death_site", map[string]any{"radius_m": explorerDeathDropM}, crewmateToolTimeout)
	if err != nil {
		return 0, 0, err
	}
	var rows []struct {
		Class string          `json:"class"`
		Name  string          `json:"name"`
		Loc   json.RawMessage `json:"loc"`
		LocM  json.RawMessage `json:"loc_m"`
	}
	// The mod may encode an empty list as {}.
	if raw := strings.TrimSpace(string(result["drops"])); raw != "{}" && json.Unmarshal(result["drops"], &rows) != nil {
		return 0, 0, errors.New("invalid death drops")
	}
	found, pressed := 0, 0
	for _, row := range rows {
		loc, ok := explorerPointFrom(row.LocM, 1)
		if !ok {
			loc, ok = explorerPointFrom(row.Loc, 100)
		}
		// Without its own death record, the game lists every loaded drop.
		if !ok || explorerDistance(loc, d.loc) > explorerDeathDropM {
			continue
		}
		found++
		out := e.lootContainer(ctx, explorerActor{Class: row.Class, Name: row.Name, Loc: loc})
		if !out.OK {
			return pressed, found, errors.New(out.Reason)
		}
		pressed++
		e.deathNote("progress", fmt.Sprintf("looted %s at %.1f,%.1f m: %s", row.Class, loc.X, loc.Y, out.Reason))
	}
	if found == 0 {
		e.deathNote("progress", fmt.Sprintf("reached the death site at %.1f,%.1f m; no dropped items found", d.loc.X, d.loc.Y))
	}
	return pressed, found, nil
}
