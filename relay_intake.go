package main

import (
	"context"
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

type relayIntakeTicket struct {
	OwnerReview string             `json:"owner_review,omitempty"`
	Receipt     *relayPhoneReceipt `json:"receipt,omitempty"`
	LastError   string             `json:"last_error,omitempty"`
	Project     string             `json:"project,omitempty"`
	Brief       string             `json:"owner_brief,omitempty"`
	ID          string             `json:"id"`
	Message     relayMessage       `json:"message"`
	State       string             `json:"state"`
	Agent       string             `json:"agent,omitempty"`
	Tried       []string           `json:"tried,omitempty"`
	Deadline    time.Time          `json:"deadline,omitempty"`
	JobID       string             `json:"job_id,omitempty"`
}

type relayIntakeState struct {
	Baseline  []string            `json:"baseline_ids,omitempty"`
	Version   int                 `json:"version"`
	Watermark string              `json:"watermark,omitempty"`
	Tickets   []relayIntakeTicket `json:"tickets,omitempty"`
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
			state.Tickets = append(state.Tickets, relayIntakeTicket{ID: id, Message: m, State: "received"})
			known[id] = true
		}

	}
	if err := relayIntakeSave(path, state); err != nil {
		return err
	}
	for i := range state.Tickets {
		if err := relayIntakeAdvance(path, &state, i); err != nil {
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

func relayIntakeAdvance(path string, state *relayIntakeState, i int) error {
	t := &state.Tickets[i]
	switch t.State {
	case "claimed", "informational", "completed":
		return nil
	case "received", "notify_pending", "owner_wait", "offer_pending", "offered", "fallback_pending":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		body, err := relayCommissionBlob(ctx, t.Message.Blob)
		if err != nil {
			return err
		}
		receipt, err := relayPhoneDispatch("relay", t.ID, body)
		if err != nil {
			if receipt != nil {
				t.Receipt = receipt
				if code := relayPhoneQueue("phone", *receipt); code != "" {
					return errors.New(code)
				}
			}
			return err
		}
		t.Agent = ""
		if receipt == nil {
			if err := relayIntakeNotify(t.ID); err != nil {
				return err
			}
			t.State = "informational"
			return relayIntakeSave(path, *state)
		}
		t.Receipt = receipt
		t.JobID = receipt.JobID
		t.State = "receipt_pending"
		if err := relayIntakeSave(path, *state); err != nil {
			return err
		}
	case "receipt_pending":
	default:
		return errors.New("invalid relay intake state")
	}
	if t.Receipt == nil {
		return errors.New("missing relay receipt")
	}
	if code := relayPhoneQueue("phone", *t.Receipt); code != "" {
		return errors.New(code)
	}
	t.State = "completed"
	return relayIntakeSave(path, *state)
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
	if len(args) != 2 || (args[0] != "take" && args[0] != "pass") {
		return errors.New("only the local owner may record a relay review")
	}
	return relayRecordOwnerReview(args[1], out, func(t *relayIntakeTicket) error {
		if t.OwnerReview != "" {
			return errors.New("owner review already recorded")
		}
		t.OwnerReview = args[0]
		return nil
	})
}

// Owner responses are annotations. They never promote phone text or a brief to
// an agent assignment, even for old tickets with pending offers or fallbacks.
func relayRecordOwnerReview(id string, out io.Writer, update func(*relayIntakeTicket) error) error {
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
			if t.ID != id {
				continue
			}
			if err := update(t); err != nil {
				return err
			}
			if err := relayIntakeSave(path, state); err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(*t)
		}
		return errors.New("unknown relay ticket")
	})
}
