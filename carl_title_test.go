package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCarlTitle(t *testing.T) {
	got := carlTitle("gemma4:26b", "/home/u/work/agent-bridge", "  fix the\n\tbuild\x1b ", true)
	if got != "● Carl · agent-bridge — fix the build" {
		t.Fatalf("title %q", got)
	}
	if got := carlTitle("gpt-oss:20b", "/", "", false); got != "○ Carl — idle (gpt-oss:20b)" {
		t.Fatalf("idle %q", got)
	}
	long := carlTaskSummary(strings.Repeat("é", 200))
	if n := len([]rune(long)); n != carlTitleMax || !strings.HasSuffix(long, "…") {
		t.Fatalf("summary length %d %q", n, long)
	}
	var b bytes.Buffer
	setCarlTitle(&b, "x")
	if b.String() != "\x1b]2;x\x07" {
		t.Fatalf("osc %q", b.String())
	}
}
