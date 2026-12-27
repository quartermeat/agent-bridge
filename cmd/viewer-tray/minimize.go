//go:build linux && cgo

package main

import (
	"bufio"
	"context"
	"log"
	"os/exec"
	"strconv"
	"strings"
)

// Observe KWin's client list only while the terminal starts. Once it appears,
// subscribe to that window's ICCCM state alone. No timers or idle helpers.
func watchMinimize(ctx context.Context, pid int, events chan<- event) {
	go func() {
		var id string
		spy(ctx, []string{"-root", "_NET_CLIENT_LIST"}, func(line string) bool {
			if !strings.HasPrefix(line, "_NET_CLIENT_LIST") {
				return false
			}
			output, err := exec.CommandContext(ctx, "xdotool", "search", "--pid", strconv.Itoa(pid)).Output()
			if err != nil {
				return false
			}
			for _, win := range strings.Fields(string(output)) {
				n, err := strconv.ParseUint(win, 10, 32)
				if err == nil && strings.Contains(line+",", " 0x"+strconv.FormatUint(n, 16)+",") {
					id = win
					return true
				}
			}
			return false
		})
		if id == "" {
			return
		}
		spy(ctx, []string{"-id", id, "WM_STATE"}, func(line string) bool {
			if strings.TrimSpace(line) == "window state: Iconic" {
				events <- event{minimize, pid}
				return true
			}
			return false
		})
	}()
}

func spy(parent context.Context, args []string, stop func(string) bool) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.CommandContext(ctx, "xprop", append([]string{"-spy"}, args...)...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		log.Print(err)
		return
	}
	if err = cmd.Start(); err != nil {
		if ctx.Err() == nil {
			log.Print(err)
		}
		return
	}
	scan := bufio.NewScanner(pipe)
	for scan.Scan() {
		if stop(scan.Text()) {
			cancel()
			break
		}
	}
	_ = cmd.Wait()
}
