package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const relayIntakeWait = 5 * time.Minute

type relayIntakeTicket struct {
	LastError string       `json:"last_error,omitempty"`
	Project   string       `json:"project,omitempty"`
	Brief     string       `json:"owner_brief,omitempty"`
	ID        string       `json:"id"`
	Message   relayMessage `json:"message"`
	State     string       `json:"state"`
	Agent     string       `json:"agent,omitempty"`
	Tried     []string     `json:"tried,omitempty"`
	Deadline  time.Time    `json:"deadline,omitempty"`
	JobID     string       `json:"job_id,omitempty"`
}

type relayIntakeState struct {
	Baseline  []string            `json:"baseline_ids,omitempty"`
	Version   int                 `json:"version"`
	Watermark string              `json:"watermark,omitempty"`
	Tickets   []relayIntakeTicket `json:"tickets,omitempty"`
}

type relayIntakeEffects struct {
	Now        func() time.Time
	Notify     func(string) error
	Candidates func() ([]string, error)
	Offer      func(string, string) error
	Fallback   func(string, relayMessage) (string, error)
}

func relayIntakeProduction() relayIntakeEffects {
	return relayIntakeEffects{time.Now, relayIntakeNotify, relayIntakeCandidates, relayIntakeOffer, relayIntakeFallback}
}

func relayIntakePath() (string, error) {
	status, err := relayStatePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(status), "intake.json"), nil
}

func relayIntakeRead(path string) (relayIntakeState, error) {
	var state relayIntakeState
	f, err := pipeOpenSafe(path, os.O_RDONLY)
	if err != nil {
		return state, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return state, err
	}
	if len(b) > 1<<20 {
		return state, errors.New("relay intake exceeds size limit")
	}
	if err := json.Unmarshal(b, &state); err != nil {
		return state, err
	}
	if state.Version != 1 {
		return state, errors.New("unsupported relay intake version")
	}
	seen := make(map[string]bool)
	for _, ticket := range state.Tickets {
		if ticket.ID == "" || seen[ticket.ID] || relayIntakeID(ticket.Message) != ticket.ID {
			return state, errors.New("invalid relay intake ticket")
		}
		seen[ticket.ID] = true
	}
	return state, nil
}

func relayIntakeSave(path string, state relayIntakeState) error {
	tmp := path + ".tmp"
	f, err := pipeOpenSafe(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err = enc.Encode(state); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if info, err := os.Stat(tmp); err != nil {
		return err
	} else if info.Size() > 1<<20 {
		return errors.New("relay intake exceeds size limit; previous state retained")
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return pipeSyncDir(filepath.Dir(path))
}

func relayIntakeID(m relayMessage) string {
	parts := relayFilename.FindStringSubmatch(m.Path)
	if parts == nil || parts[3] != "termux" || parts[4] != "pc" || m.From != "termux" || m.To != "pc" || !relaySHA.MatchString(m.Blob) {
		return ""
	}
	if _, err := time.Parse("2006-01-02", parts[1]); err != nil {
		return ""
	}
	const prefix = "https://github.com/" + relayRepository + "/blob/"
	if !strings.HasPrefix(m.URL, prefix) || !strings.HasSuffix(m.URL, "/"+m.Path) {
		return ""
	}
	commit := strings.TrimSuffix(strings.TrimPrefix(m.URL, prefix), "/"+m.Path)
	if !relaySHA.MatchString(commit) {
		return ""
	}
	return parts[1] + "-" + parts[2]
}

// Called under the relay sync lock after a successful, validated poll.
func relayIntakeTick(s relayState, previous *relayState, out io.Writer) error {
	return relayIntakeTickWith(s, previous, out, relayIntakeProduction())
}

func relayIntakeTickWith(s relayState, previous *relayState, out io.Writer, fx relayIntakeEffects) error {
	path, err := relayIntakePath()
	if err != nil {
		return err
	}
	state, err := relayIntakeRead(path)
	if os.IsNotExist(err) {
		state = relayIntakeState{Version: 1}
		baseline := previous
		first := baseline == nil || baseline.LastSuccess == nil
		if first {
			baseline = &s
		}
		items := append([]relayMessage(nil), baseline.Messages...)
		items = append(items, baseline.inbound...)
		if baseline.LatestInbound != nil {
			items = append(items, *baseline.LatestInbound)
		}
		initial := map[string]bool{}
		for _, m := range items {
			if id := relayIntakeID(m); id != "" && !initial[id] {
				initial[id] = true
				state.Baseline = append(state.Baseline, id)
			}
		}
		// An older truncated index lacks the full historical membership.
		if baseline.Total > len(baseline.Messages) && len(baseline.inbound) == 0 && baseline.LatestInbound != nil {
			state.Watermark = baseline.LatestInbound.Path
		}
		if first {
			return relayIntakeSave(path, state)
		}
	} else if err != nil {
		return err
	}
	messages := append([]relayMessage(nil), s.Messages...)
	messages = append(messages, s.inbound...)
	if s.LatestInbound != nil {
		messages = append(messages, *s.LatestInbound)
	}
	sort.Slice(messages, func(i, j int) bool { return messages[i].Path < messages[j].Path })
	known := make(map[string]bool, len(state.Tickets))
	for _, id := range state.Baseline {
		known[id] = true
	}
	for _, ticket := range state.Tickets {
		known[ticket.ID] = true
	}
	for _, m := range messages {
		id := relayIntakeID(m)
		if id == "" || m.Path <= state.Watermark {
			continue
		}
		if !known[id] {
			state.Tickets = append(state.Tickets, relayIntakeTicket{ID: id, Message: m, State: "notify_pending"})
			known[id] = true
		}

	}
	if err := relayIntakeSave(path, state); err != nil {
		return err
	}
	for i := range state.Tickets {
		if err := relayIntakeAdvance(path, &state, i, fx); err != nil {
			fmt.Fprintf(out, "relay intake %s: %v\n", state.Tickets[i].ID, err)
			state.Tickets[i].LastError = err.Error()
			if err := relayIntakeSave(path, state); err != nil {
				return err
			}
		} else if state.Tickets[i].LastError != "" {
			state.Tickets[i].LastError = ""
			if err := relayIntakeSave(path, state); err != nil {
				return err
			}
		}
	}
	return nil
}

func relayIntakeAdvance(path string, state *relayIntakeState, i int, fx relayIntakeEffects) error {
	t := &state.Tickets[i]
	switch t.State {
	case "notify_pending":
		if err := fx.Notify(t.ID); err != nil {
			return err
		}
		t.State, t.Deadline = "owner_wait", fx.Now().Add(relayIntakeWait)
		return relayIntakeSave(path, *state)
	case "owner_wait":
		if fx.Now().Before(t.Deadline) {
			return nil
		}
		return relayIntakeNext(path, state, i, fx)
	case "offer_pending":
		if err := fx.Offer(t.ID, t.Agent); err != nil {
			return err
		}
		t.State, t.Deadline = "offered", fx.Now().Add(relayIntakeWait)
		return relayIntakeSave(path, *state)
	case "offered":
		if fx.Now().Before(t.Deadline) {
			return nil
		}
		t.Tried = append(t.Tried, t.Agent)
		t.Agent = ""
		return relayIntakeNext(path, state, i, fx)
	case "fallback_pending":
		job, err := fx.Fallback(t.ID, t.Message)
		if err != nil {
			return err
		}
		if !relayIdentifier.MatchString(job) {
			return errors.New("fallback returned invalid job ID")
		}
		t.JobID, t.State = job, "claimed"
		return relayIntakeSave(path, *state)
	case "claimed":
		return nil
	default:
		return errors.New("invalid relay intake state")
	}
}

func relayIntakeNext(path string, state *relayIntakeState, i int, fx relayIntakeEffects) error {
	t := &state.Tickets[i]
	candidates, err := fx.Candidates()
	if err != nil {
		return err
	}
	sort.Strings(candidates)
	tried := make(map[string]bool, len(t.Tried))
	for _, other := range state.Tickets {
		if other.ID != t.ID && (other.State == "offer_pending" || other.State == "offered" && fx.Now().Before(other.Deadline)) {
			tried[other.Agent] = true
		}
	}
	for _, id := range t.Tried {
		tried[id] = true
	}
	for _, id := range candidates {
		if !relayIdentifier.MatchString(id) || tried[id] {
			continue
		}
		t.Agent, t.State = id, "offer_pending"
		if err := relayIntakeSave(path, *state); err != nil {
			return err
		}
		return relayIntakeAdvance(path, state, i, fx)
	}
	t.State = "fallback_pending"
	if err := relayIntakeSave(path, *state); err != nil {
		return err
	}
	return relayIntakeAdvance(path, state, i, fx)
}

func relayIntakeCommand(args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "inbox" {
		path, err := relayIntakePath()
		if err != nil {
			return err
		}
		state, err := relayIntakeRead(path)
		if os.IsNotExist(err) {
			return json.NewEncoder(out).Encode([]relayIntakeTicket{})
		}
		if err != nil {
			return err
		}
		if state.Tickets == nil {
			state.Tickets = []relayIntakeTicket{}
		}
		return json.NewEncoder(out).Encode(state.Tickets)
	}
	if (len(args) != 2 && len(args) != 3) || (args[0] != "take" && args[0] != "pass") {
		return errors.New("usage: agent-bridge relay inbox|take ID [EPM_ID]|pass ID [EPM_ID]")
	}
	path, err := relayIntakePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := pipeCheckDir(dir); err != nil {
		return err
	}
	return withModelLock(dir, func() error {
		state, err := relayIntakeRead(path)
		if err != nil {
			return err
		}
		for i := range state.Tickets {
			t := &state.Tickets[i]
			if t.ID != args[1] {
				continue
			}
			actor := "owner"
			if len(args) == 3 {
				actor = args[2]
				if !relayIdentifier.MatchString(actor) || actor != t.Agent || (t.State != "offered" && t.State != "offer_pending") {
					return errors.New("EPM is not the current offer recipient")
				}
			} else if t.State != "owner_wait" && t.State != "notify_pending" {
				return errors.New("owner response window has closed")
			}
			if args[0] == "take" {
				if t.State == "claimed" {
					return errors.New("relay ticket already claimed")
				}
				t.State, t.Agent = "claimed", actor
			} else {
				if actor != "owner" {
					t.Tried = append(t.Tried, actor)
				}
				t.State, t.Agent = "owner_wait", ""
				t.Deadline = time.Time{}
			}
			if err := relayIntakeSave(path, state); err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(*t)
		}
		return errors.New("unknown relay ticket")
	})
}
