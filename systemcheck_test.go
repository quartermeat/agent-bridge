package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSystemCheckAggregationAndLatest(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	ok := func() systemCheckProbe { return systemCheckProbe{Status: "ok"} }
	calls := 0
	sources := systemCheckSources{func(time.Time) systemCheckProbe { calls++; return ok() }, func(context.Context) systemCheckProbe { calls++; return ok() }, func(context.Context) systemCheckProbe {
		calls++
		return systemCheckProbe{Status: "unavailable", Reason: "nvidia_smi_missing"}
	}, func() systemCheckProbe { calls++; return ok() }, func() systemCheckProbe { calls++; return ok() }, func() time.Time { return now }}
	r := systemCheckCollect(context.Background(), sources)
	if r.Result != "ok" || calls != 5 {
		t.Fatalf("record %+v calls %d", r, calls)
	}
	path, err := systemCheckPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := systemCheckAppend(path, r); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("log mode: %v %v", info, err)
	}
	info, err = os.Stat(filepath.Dir(path))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("dir mode: %v %v", info, err)
	}
	sources.memory = func() systemCheckProbe { return systemCheckProbe{Status: "degraded", Reason: "memory_low"} }
	r = systemCheckCollect(context.Background(), sources)
	if r.Result != "degraded" {
		t.Fatalf("record %+v", r)
	}
	if err := systemCheckAppend(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := systemCheckLatest(path)
	if err != nil || got.Result != "degraded" {
		t.Fatalf("latest %+v %v", got, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(bytes.Split(bytes.TrimSpace(b), []byte("\n"))) != 2 {
		t.Fatalf("expected two records: %s", b)
	}
	var out bytes.Buffer
	if err := systemCheckCommand([]string{"--latest"}, &out); err != nil {
		t.Fatal(err)
	}
	var shown systemCheckRecord
	if err := json.Unmarshal(out.Bytes(), &shown); err != nil || shown.Result != "degraded" {
		t.Fatalf("output %s %v", out.String(), err)
	}
	if calls != 9 {
		t.Fatalf("latest ran probes: %d", calls)
	}
}

func TestSystemCheckMonitorFreshness(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	now := time.Now().UTC()
	if got := systemCheckMonitor(now); got.Reason != "snapshot_unavailable" {
		t.Fatal(got)
	}
	path, err := latestPath()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		age    time.Duration
		status string
	}{{20 * time.Second, "ok"}, {31 * time.Second, "degraded"}} {
		b, _ := json.Marshal(map[string]any{"version": 1, "sampled_at": now.Add(-tc.age)})
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		if got := systemCheckMonitor(now); got.Status != tc.status {
			t.Fatalf("age %v: %+v", tc.age, got)
		}
	}
}

func TestSystemCheckOllamaHTTPNoInference(t *testing.T) {
	requests := 0
	client := &http.Client{Transport: systemCheckRoundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Method != "GET" || r.URL.Path != "/api/tags" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	if got := systemCheckOllamaWithClient(context.Background(), "http://127.0.0.1:11434", client); got.Status != "ok" || requests != 1 {
		t.Fatalf("probe %+v requests %d", got, requests)
	}
	client.Transport = systemCheckRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if got := systemCheckOllamaWithClient(context.Background(), "http://127.0.0.1:11434", client); got.Status != "degraded" {
		t.Fatal(got)
	}
}

type systemCheckRoundTrip func(*http.Request) (*http.Response, error)

func (f systemCheckRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSystemCheckLatestMalformedAndSchedule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.jsonl")
	if _, err := systemCheckLatest(path); err == nil {
		t.Fatal("missing log accepted")
	}
	if err := os.WriteFile(path, []byte("{bad}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := systemCheckLatest(path); err == nil {
		t.Fatal("malformed record accepted")
	}
	b, err := os.ReadFile("packaging/carl-system-check.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := parseScheduleYAML(b)
	if err != nil || s.Kind != "script" || s.OnCalendar != "hourly" || strings.Join(s.Command, " ") != "/home/quartermeat/.local/bin/carl system-check" || s.Timeout != "30s" {
		t.Fatalf("schedule %+v %v", s, err)
	}
}
