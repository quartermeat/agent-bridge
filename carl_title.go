package main

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode"
)

// carlTitleMax keeps the summary short enough for one desktop grid cell;
// the window manager elides anything that still does not fit.
const carlTitleMax = 72

// carlTitle builds the terminal window title Carl shows above the
// File/Edit menubar: who is running, where, and what the current task is.
func carlTitle(model, cwd, task string, busy bool) string {
	parts := []string{"Carl"}
	if dir := filepath.Base(cwd); cwd != "" && dir != "/" && dir != "." {
		parts = append(parts, dir)
	}
	summary := carlTaskSummary(task)
	if summary == "" {
		summary = "idle"
		if model != "" {
			summary = "idle (" + model + ")"
		}
	}
	mark := "○ "
	if busy {
		mark = "● "
	}
	return mark + strings.Join(parts, " · ") + " — " + summary
}

// carlTaskSummary flattens a prompt to one printable line, capped in runes.
func carlTaskSummary(task string) string {
	task = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, task)
	task = strings.Join(strings.Fields(task), " ")
	if r := []rune(task); len(r) > carlTitleMax {
		task = strings.TrimSpace(string(r[:carlTitleMax-1])) + "…"
	}
	return task
}

// setCarlTitle writes an OSC 2 window-title sequence.
func setCarlTitle(w io.Writer, title string) {
	fmt.Fprintf(w, "\x1b]2;%s\x07", title)
}
