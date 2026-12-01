package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	chatTimerLimit         = 64
	chatTimerMaximum       = 24 * time.Hour
	chatTimerDefaultPrompt = "Reply with exactly lowercase ping and nothing else."
)

var (
	chatTimerDuration = regexp.MustCompile(`(?i)^([0-9]+)\s*(s|sec|secs|second|seconds|m|min|mins|minute|minutes|h|hr|hrs|hour|hours)$`)
	chatTimerDirect   = regexp.MustCompile(`(?i)^(?:ping me in|set a timer for|set timer for)\s+([0-9]+\s*(?:s|sec|secs|second|seconds|m|min|mins|minute|minutes|h|hr|hrs|hour|hours))[.]?$`)
)

type chatTimer struct {
	id, prompt string
	duration   time.Duration
	clock      *time.Timer
}

type chatTimerQueue struct {
	mu       sync.Mutex
	active   map[string]*chatTimer
	pending  []*chatTimer
	ready    chan struct{}
	closed   bool
	session  string
	warnings io.Writer
}

type chatTimerEvent struct {
	Version    int       `json:"v"`
	Time       time.Time `json:"time"`
	Session    string    `json:"session"`
	Timer      string    `json:"timer"`
	Event      string    `json:"event"`
	Outcome    string    `json:"outcome,omitempty"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	Custom     bool      `json:"custom_callback,omitempty"`
}

func newChatTimerQueue(s *harnessSession) *chatTimerQueue {
	return &chatTimerQueue{active: make(map[string]*chatTimer), ready: make(chan struct{}, 1), session: s.diagnosticSessionID(), warnings: s.warningWriter()}
}

func (q *chatTimerQueue) log(t *chatTimer, event, outcome string) {
	p, err := harnessLogPath("timers.jsonl")
	if err == nil {
		err = appendHarnessJSONL(p, chatTimerEvent{Version: 1, Time: time.Now().UTC(), Session: q.session, Timer: t.id, Event: event, Outcome: outcome, DurationMS: t.duration.Milliseconds(), Custom: t.prompt != chatTimerDefaultPrompt}, false)
	}
	if err != nil {
		fmt.Fprintln(q.warnings, "Carl: timer log unavailable:", err)
	}
}

func parseChatTimerDuration(raw string) (time.Duration, error) {
	match := chatTimerDuration.FindStringSubmatch(strings.TrimSpace(raw))
	if match == nil {
		return 0, errors.New("invalid timer duration; use a whole number with seconds, minutes, or hours")
	}
	n, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil || n < 1 {
		return 0, errors.New("timer duration must be at least one second")
	}
	var unit time.Duration
	switch strings.ToLower(match[2])[0] {
	case 's':
		unit = time.Second
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	}
	if n > int64(chatTimerMaximum/unit) {
		return 0, errors.New("timer duration exceeds 24 hours")
	}
	return time.Duration(n) * unit, nil
}

func (q *chatTimerQueue) arm(duration time.Duration, prompt string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return errors.New("timer session closed")
	}
	if len(q.active)+len(q.pending) >= chatTimerLimit {
		return errors.New("timer queue is full")
	}
	t := &chatTimer{id: harnessRandomID(), prompt: prompt, duration: duration}
	q.active[t.id] = t
	q.log(t, "armed", "")
	t.clock = time.AfterFunc(duration, func() {
		q.mu.Lock()
		if q.closed {
			q.mu.Unlock()
			return
		}
		delete(q.active, t.id)
		q.pending = append(q.pending, t)
		q.log(t, "fired", "")
		q.syncReadyLocked()
		q.mu.Unlock()
	})
	return nil
}

// The token represents pending work, not a count of expirations. A selected
// wake may lose to a human line, so that path calls rearmReady.
func (q *chatTimerQueue) syncReadyLocked() {
	if len(q.pending) > 0 && !q.closed {
		select {
		case q.ready <- struct{}{}:
		default:
		}
		return
	}
	select {
	case <-q.ready:
	default:
	}
}

func (q *chatTimerQueue) rearmReady() {
	q.mu.Lock()
	q.syncReadyLocked()
	q.mu.Unlock()
}

func (q *chatTimerQueue) hasPending() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.closed && len(q.pending) > 0
}

func (q *chatTimerQueue) pop() *chatTimer {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || len(q.pending) == 0 {
		return nil
	}
	t := q.pending[0]
	q.pending[0] = nil
	q.pending = q.pending[1:]
	q.syncReadyLocked()
	return t
}

func (q *chatTimerQueue) close() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.closed = true
	var cancelled []*chatTimer
	for _, t := range q.active {
		t.clock.Stop()
		cancelled = append(cancelled, t)
	}
	cancelled = append(cancelled, q.pending...)
	q.active = nil
	q.pending = nil
	for _, t := range cancelled {
		q.log(t, "outcome", "cancelled")
	}
	q.syncReadyLocked()
	q.mu.Unlock()
}

func (s *harnessSession) startTimer(rawDuration, prompt string) string {
	if !s.Interactive || s.PromptFile || s.JobID != "" {
		return "error: timers are available only in interactive Carl sessions"
	}
	duration, err := parseChatTimerDuration(rawDuration)
	if err != nil {
		return "error: " + err.Error()
	}
	if prompt == "" {
		prompt = chatTimerDefaultPrompt
	}
	if len(prompt) > 4096 {
		return "error: callback prompt exceeds 4096 bytes"
	}
	if s.Timers == nil {
		s.Timers = newChatTimerQueue(s)
	}
	if err := s.Timers.arm(duration, prompt); err != nil {
		return "error: " + err.Error()
	}
	return "timer armed for " + duration.String()
}

// directTimer handles only complete imperative lines. Other requests continue
// to the model, where start_timer can carry custom callback instructions.
func (s *harnessSession) directTimer(line string) (bool, string) {
	var result string
	if line == "/timer" {
		return true, "error: usage: /timer DURATION"
	}
	if strings.HasPrefix(line, "/timer ") {
		result = s.startTimer(strings.TrimSpace(strings.TrimPrefix(line, "/timer ")), "")
	} else if match := chatTimerDirect.FindStringSubmatch(line); match != nil {
		result = s.startTimer(match[1], "")
	} else {
		return false, ""
	}
	if !strings.HasPrefix(result, "error:") {
		s.ensureHistory(line)
		s.Messages = append(s.Messages, harnessMessage{Role: "user", Content: line}, harnessMessage{Role: "assistant", Content: result})
	}
	return true, result
}

// deliverTimers runs after the foreground turn has ended. It never runs model
// work concurrently with another turn and handles Ctrl-C without losing input.
func (s *harnessSession) deliverTimers(ctx context.Context, base string, signals <-chan os.Signal) {
	if s.Timers == nil {
		return
	}
	for {
		t := s.Timers.pop()
		if t == nil {
			return
		}
		turnCtx, cancel := context.WithCancel(ctx)
		result := make(chan error, 1)
		go func() { _, err := s.turnMode(turnCtx, t.prompt, base, true); result <- err }()
		var err error
		select {
		case err = <-result:
		case <-signals:
			cancel()
			err = <-result
			if err == nil {
				err = context.Canceled
			}
		}
		cancel()
		if err != nil {
			s.Timers.log(t, "outcome", "failed")
			fmt.Fprintln(s.warningWriter(), "Carl: timer callback failed:", err)
		} else {
			s.Timers.log(t, "outcome", "delivered")
		}
		s.publishActivity("ready", "", false, false)
	}
}
