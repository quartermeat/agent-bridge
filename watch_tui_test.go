package main

import (
	"strings"
	"testing"
	"time"
)

func TestWatchScreenClippingAndScroll(t *testing.T) {
	lines := []string{"zero", "one", "two", "three", "four", "five"}
	v := watchView{offset: 2}
	frame := watchScreen(lines, 12, 4, &v, "daemon", time.Unix(0, 0))
	if strings.Contains(frame, "zero") || strings.Contains(frame, "five") || !strings.Contains(frame, "two") || !strings.Contains(frame, "four") {
		t.Fatalf("bad viewport: %q", frame)
	}
	statusFrame := watchScreen(lines, 120, 4, &v, "daemon", time.Unix(0, 0))
	if !strings.Contains(statusFrame, "3–5/6") {
		t.Fatalf("status range: %q", frame)
	}
	if !applyWatchKey(&v, "bottom", 6, 4) || v.offset != 3 {
		t.Fatalf("bottom: %+v", v)
	}
	applyWatchKey(&v, "pageUp", 6, 4)
	if v.offset != 1 {
		t.Fatalf("page up: %+v", v)
	}
	v.offset = 99
	watchScreen(lines, 20, 4, &v, "direct", time.Now())
	if v.offset != 3 {
		t.Fatalf("clamp: %+v", v)
	}
}
func TestANSITruncation(t *testing.T) {
	input := "\x1b[31mab界c\x1b[0m"
	got := truncateANSI(input, 4, true)
	if got != "\x1b[31mab界" {
		t.Fatalf("truncated %q", got)
	}
	if plainText(input) != "ab界c" {
		t.Fatalf("plain %q", plainText(input))
	}
	if truncateANSI("e\u0301x", 1, true) != "e\u0301" {
		t.Fatal("combining rune split")
	}
}
func TestWatchSelection(t *testing.T) {
	lines := []string{"title", "*** ALERT ***", "claude  active               model  /tmp", "codex   ready                model  /tmp", "carl    tool_use             model  /tmp", "local   loaded               model  /tmp", "", "Bridge jobs:", "  j1                       running    work", "  j2                       completed  done", "", "Steinberger:", "  healthy", "", "VRAM:", "  GPU 0"}
	active := strings.Join(selectWatchLines(lines, filterActive, false), "\n")
	if !strings.Contains(active, "running") || strings.Contains(active, "completed") || strings.Contains(active, "ready") {
		t.Fatalf("active: %s", active)
	}
	jobs := strings.Join(selectWatchLines(lines, filterJobs, false), "\n")
	if strings.Contains(jobs, "GPU 0") || !strings.Contains(jobs, "j1") {
		t.Fatalf("jobs: %s", jobs)
	}
	local := strings.Join(selectWatchLines(lines, filterLocal, false), "\n")
	if !strings.Contains(local, "local") || !strings.Contains(local, "carl") || !strings.Contains(local, "GPU 0") || strings.Contains(local, "j1") {
		t.Fatalf("local: %s", local)
	}
	compact := strings.Join(selectWatchLines(lines, filterAll, true), "\n")
	if strings.Contains(compact, "ready") || strings.Contains(compact, "completed") || strings.Contains(compact, "GPU 0") || !strings.Contains(compact, "carl") || !strings.Contains(compact, "j1") {
		t.Fatalf("compact: %s", compact)
	}
}
func TestKeyDecoder(t *testing.T) {
	cases := map[string]string{"j": "down", "k": "up", " ": "pageDown", "g": "top", "G": "bottom", "c": "compact", "f": "filter", "q": "quit", "\x1b[A": "up", "\x1b[B": "down", "\x1b[5~": "pageUp", "\x1b[6~": "pageDown"}
	for input, want := range cases {
		d := keyDecoder{}
		got := ""
		for i := 0; i < len(input); i++ {
			got = d.feed(input[i])
		}
		if got != want {
			t.Errorf("%q: %q want %q", input, got, want)
		}
	}
}
func TestPlainFrameNoEscapes(t *testing.T) {
	s := Snapshot{SampledAt: time.Now(), GPUs: []GPU{{Index: 0, MemoryUsedMiB: 95, MemoryTotalMiB: 100}}}
	frame := plainText(strings.Join(renderWatchFrame(s, "direct", map[string]TokenUsage{}), "\n"))
	if strings.Contains(frame, "\x1b") || !strings.Contains(frame, "HIGH VRAM") || !strings.Contains(frame, "Bridge jobs:") {
		t.Fatalf("plain frame: %q", frame)
	}
}

func TestWatchHidesIdleLocalAndLoadedOllamaRows(t *testing.T) {
	s := Snapshot{
		SampledAt: time.Now(),
		Agents: []AgentUsage{
			{ID: "idle-local", Provider: "local", ActivityState: "idle", Model: "old-local"},
			{ID: "loaded-ollama", Provider: "local", Name: "ollama", ActivityState: "loaded", Model: "resident-model"},
		},
		Jobs:        []Job{{ID: "running-job", Status: "running"}},
		LocalModels: []LocalModel{{Name: "resident-model"}},
	}
	previous := map[string]TokenUsage{}
	frame := strings.Join(renderWatchFrame(s, "test", previous), "\n")
	for _, want := range []string{"No fresh agent activity.", "running-job", "Loaded Ollama models:", "resident-model: VRAM"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q in frame: %s", want, frame)
		}
	}
	for _, hidden := range []string{"old-local", "local   loaded", "local   idle"} {
		if strings.Contains(frame, hidden) {
			t.Errorf("unexpected %q in frame: %s", hidden, frame)
		}
	}
	if len(previous) != 0 || len(s.Agents) != 2 {
		t.Fatalf("render changed hidden usage or snapshot: previous=%v agents=%v", previous, s.Agents)
	}
}

func TestWatchKeepsActiveLocalAndClaudeRows(t *testing.T) {
	s := Snapshot{
		SampledAt: time.Now(),
		Agents: []AgentUsage{
			{ID: "idle-local", Provider: "local", ActivityState: "idle", Model: "old-local"},
			{ID: "working-local", Provider: "local", ActivityState: "working", Model: "live-local"},
			{ID: "error-local", Provider: "local", ActivityState: "error", Model: "failed-local"},
			{ID: "halted-local", Provider: "local", ActivityState: "halted", Model: "halted-local"},
			{ID: "idle-claude", Provider: "claude", ActivityState: "idle", Model: "claude-model"},
			{ID: "active-codex", Provider: "codex", ActivityState: "active", Model: "codex-model"},
		},
	}
	frame := strings.Join(renderWatchFrame(s, "test", map[string]TokenUsage{}), "\n")
	for _, want := range []string{"live-local", "failed-local", "halted-local", "claude-model", "codex-model"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q in frame: %s", want, frame)
		}
	}
	if strings.Contains(frame, "old-local") || strings.Contains(frame, "No fresh agent activity.") {
		t.Fatalf("incorrect visible agent count or idle filtering: %s", frame)
	}
}

func TestWatchFallbackAndStaleLimits(t *testing.T) {
	s := Snapshot{
		SampledAt:      time.Now(),
		ProviderLimits: []ProviderLimit{{Provider: "codex", Window: "5h", Stale: true}},
		Jobs: []Job{
			{ID: "halted", Name: "backpressure", Status: "halted"},
			{ID: "fallback", Name: "continue work", Status: "running", FallbackFor: "halted", SessionID: "session"},
		},
		Agents: []AgentUsage{{ID: "worker", Provider: "claude", ActivityState: "active", SessionID: "session"}},
	}
	lines := renderWatchFrame(s, "direct", map[string]TokenUsage{})
	frame := strings.Join(lines, "\n")
	if strings.Count(frame, "fallback for halted (backpressure)") != 2 || !strings.Contains(frame, "5h reset (stale, 0%)") {
		t.Fatalf("frame: %s", frame)
	}
	compact := strings.Join(selectWatchLines(lines, filterAll, true), "\n")
	if !strings.Contains(compact, "↺") {
		t.Fatalf("compact: %s", compact)
	}
	s.Jobs = s.Jobs[1:]
	if got := fallbackLabel(s.Jobs[0], s.Jobs); got != "fallback for halted" {
		t.Fatalf("missing original: %q", got)
	}
}

func TestWatchPhoneWidthShowsControlsAndAgent(t *testing.T) {
	s := Snapshot{SampledAt: time.Now(), Agents: []AgentUsage{{ID: "agent", Provider: "codex", ActivityState: "active", Model: "model", Cwd: "/work"}}}
	lines := renderWatchFrame(s, "direct", map[string]TokenUsage{})
	frame := watchScreen(lines, 45, 8, &watchView{}, "direct", time.Now())
	if !strings.Contains(frame, "q quit") || !strings.Contains(frame, "codex active model /work") {
		t.Fatalf("phone frame lost controls or agent: %q", frame)
	}
}
