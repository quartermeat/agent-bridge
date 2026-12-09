package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"time"
)

var relayTicketPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{2}$`)

// The private owner inbox exists before notification. A missing graphical
// session leaves the CLI available and must not wedge the routing timer.
func relayIntakeNotify(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	body := fmt.Sprintf("Review with agent-bridge relay read %s. Record your review with agent-bridge relay take %s or relay pass %s.", id, id, id)
	if err := exec.CommandContext(ctx, "notify-send", "-a", "Agent Bridge", "Relay request "+id, body).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "relay %s is in the owner inbox; desktop notification unavailable: %v\n", id, err)
	}
	return nil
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
