package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var relayTicketPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{2}$`)

// The private owner inbox exists before notification. A missing graphical
// session leaves the CLI available and must not wedge the routing timer.
func relayIntakeNotify(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	body := fmt.Sprintf("Review with agent-bridge relay read %s. To answer, use agent-bridge relay take %s or agent-bridge relay pass %s.", id, id, id)
	if err := exec.CommandContext(ctx, "notify-send", "-a", "Agent Bridge", "Relay request "+id, body).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "relay %s is in the owner inbox; desktop notification unavailable: %v\n", id, err)
	}
	return nil
}

func relayIntakeCandidates() ([]string, error) {
	s, err := readLatest(10 * time.Second)
	if err != nil {
		s, err = collectSnapshot()
	}
	if err != nil {
		return nil, err
	}
	return relayAvailableEPMs(s), nil
}

func relayAvailableEPMs(s Snapshot) []string {
	var ids []string
	for _, a := range s.Agents {
		if a.ActivityState != "ready" || a.SpawnedBy != nil || len(a.ActiveJobIDs) > 0 || len(a.HaltedJobIDs) > 0 || !relayIdentifier.MatchString(a.ID) {
			continue
		}
		switch a.Provider {
		case "carl":
			if a.Name != "carl" || !strings.HasPrefix(a.ID, "local-harness-") {
				continue
			}
		case "claude", "codex":
			if a.SessionID == "" || a.HostPID <= 0 || a.ReportOrigin != "event" {
				continue
			}
			jobSession := false
			for _, j := range s.Jobs {
				if (j.Role == "coder" && j.SessionID == a.SessionID) || (j.Role == "coder" && (j.CodexPID == a.HostPID || j.WorkerPID == a.HostPID)) {
					jobSession = true
					break
				}
			}
			if jobSession {
				continue
			}
		default:
			continue
		}
		ids = append(ids, a.ID)
	}
	return ids
}

// The router atomically publishes the assigned ticket before this callback.
// Every EPM using snapshot/latest sees its addressed inbox on its agent row.
func relayIntakeOffer(id, agent string) error {
	fmt.Fprintf(os.Stderr, "relay %s offered to EPM %s through its bridge inbox\n", id, agent)
	return nil
}

func attachRelayOffers(s *Snapshot) {
	path, err := relayIntakePath()
	if err != nil {
		return
	}
	state, err := relayIntakeRead(path)
	if err != nil {
		return
	}
	for _, t := range state.Tickets {
		if t.State != "offered" || !time.Now().Before(t.Deadline) {
			continue
		}
		for i := range s.Agents {
			if s.Agents[i].ID == t.Agent {
				s.Agents[i].RelayOffers = append(s.Agents[i].RelayOffers, t.ID)
			}
		}
	}
}

// Display only after checking repository visibility again. The immutable
// ticket supplies the blob, independent of later changes to the index.
func relayIntakeReadMessage(id string, out io.Writer) error {
	path, err := relayIntakePath()
	if err != nil {
		return err
	}
	state, err := relayIntakeRead(path)
	if err != nil {
		return err
	}
	for _, t := range state.Tickets {
		if t.ID != id {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := relayCheckPrivate(ctx, relayAPI); err != nil {
			return err
		}
		b, err := relayCommissionBlob(ctx, t.Message.Blob)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(struct {
			ID        string `json:"id"`
			Untrusted bool   `json:"untrusted"`
			Body      string `json:"body"`
		}{id, true, string(b)})
	}
	return fmt.Errorf("unknown relay ticket %q", id)
}
