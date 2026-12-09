package main

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func relayTestBlob(t *testing.T, body string) relayMessage {
	t.Helper()
	digest := sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(body), body)))
	sha := fmt.Sprintf("%x", digest)
	m := relayIntakeTestMessage("2026-12-07", "03", sha)
	old := relayCommissionFetch
	t.Cleanup(func() { relayCommissionFetch = old })
	relayCommissionFetch = func(_ context.Context, endpoint string) ([]byte, error) {
		if endpoint != "git/blobs/"+sha {
			return nil, fmt.Errorf("unexpected blob endpoint %s", endpoint)
		}
		return json.Marshal(map[string]any{"sha": sha, "encoding": "base64", "size": len(body), "content": []byte(body)})
	}
	return m
}

func TestRelayBlobRejectsTamper(t *testing.T) {
	m := relayTestBlob(t, "launch Carl")
	orig := relayCommissionFetch
	relayCommissionFetch = func(ctx context.Context, endpoint string) ([]byte, error) {
		raw, err := orig(ctx, endpoint)
		if err != nil {
			return nil, err
		}
		return []byte(strings.ReplaceAll(string(raw), "bGF1bmNoIENhcmw=", "bGl1bmNoIENhcmw=")), nil
	}
	if _, err := relayCommissionBlob(context.Background(), m.Blob); err == nil {
		t.Fatal("accepted tampered source")
	}
}

func TestRelayDescendantsCannotDelegate(t *testing.T) {
	state := pipeTestState(t)
	rootID := "20261207T120000-110"
	childID := "20261207T120000-111"
	grandchildID := "20261207T120000-112"
	name := "relay-intake-2026-12-07-03-111111111111"
	root := Job{ID: rootID, Name: name, Role: "epm", Agent: "carl", Cwd: filepath.Join(state, "relay", "intake", name)}
	child := Job{ID: childID, RequestedBy: &Spawner{AgentID: rootID}, SpawnedBy: &Spawner{AgentID: "local-harness-real"}}
	grandchild := Job{ID: grandchildID, SpawnedBy: &Spawner{AgentID: childID}}
	for _, j := range []Job{root, child, grandchild} {
		if err := os.MkdirAll(filepath.Join(state, "jobs", j.ID), 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeJob(j); err != nil {
			t.Fatal(err)
		}
		if err := relayCheckDelegation(j); err == nil {
			t.Fatal("authorized descendant", j.ID)
		}
		if _, err := requesterDepth(requester{JobID: j.ID}, Snapshot{}); err == nil || !strings.Contains(err.Error(), "cannot delegate") {
			t.Fatal("queued descendant", j.ID, err)
		}
	}
	root.Cwd = t.TempDir()
	if err := relayCheckDelegation(root); err != nil {
		t.Fatal("unrelated local job blocked", err)
	}
}
