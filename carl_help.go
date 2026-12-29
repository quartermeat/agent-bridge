package main

import (
	"fmt"
	"io"
	"os/exec"
)

func printCarlHelp(out io.Writer) {
	fmt.Fprintln(out, `Carl chat commands
  Left/Right edit the prompt. Up/Down recall prompts and restore your draft.
  / or /help           Show this list
  /models              List available models (* marks loaded models)
  /model NAME          Switch models and clear chat history
  /context             Show the current context cap
  /context N|auto      Set a token cap or restore automatic sizing
  /voice [on|off|status]  Toggle spoken replies (starts off, no microphone)
  /timer DURATION      Start a timer, e.g. /timer 5m
  /clear               Clear chat history
  /restart             Reload Carl and authenticate again with a fresh chat
  /exit                Leave Carl`)

	if _, err := exec.LookPath("carl"); err == nil {
		fmt.Fprintln(out, `
In a shell
  carl audit           Review recent tool activity
  carl perf            Show turn statistics
  carl attention       Check items needing attention
  carl system-check    Check system health
  carl desktop         Show desktop occupancy
  carl gui -- PROGRAM  Launch a graphical app`)
	}
	if _, err := exec.LookPath("carl-crew"); err == nil {
		fmt.Fprintln(out, `
Factorio in a shell
  carl-crew status     Show the latest Crew observation
  carl-crew watch      Monitor Crew for five samples
  carl-crew ask TEXT   Ask a question without authorizing action
  carl-crew order TEXT Authorize a game action
  carl-crew read ID    Read the reply to a request`)
	}
}
