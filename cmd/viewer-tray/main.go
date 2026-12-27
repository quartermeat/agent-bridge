//go:build linux && cgo

// Agent Viewer keeps only a tray icon alive between viewing sessions.
package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
)

type action int

const (
	show action = iota
	toggle
	minimize
	exited
)

type event struct {
	action action
	pid    int
}

// Only events belonging to the current terminal may dismiss it.
func (e event) next(pid int) bool {
	switch e.action {
	case show:
		return true
	case toggle:
		return pid == 0
	default:
		return pid != 0 && pid != e.pid
	}
}

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	events := make(chan event)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGUSR1)
	ready := make(chan struct{})
	go tray(events, ready)
	<-ready
	if socket := os.Getenv("NOTIFY_SOCKET"); socket != "" {
		conn, err := net.Dial("unixgram", socket)
		if err != nil {
			log.Fatal(err)
		}
		if _, err = conn.Write([]byte("READY=1")); err != nil {
			log.Fatal(err)
		}
		conn.Close()
		os.Unsetenv("NOTIFY_SOCKET")
	}
	var terminal *exec.Cmd
	for {
		var e event
		select {
		case <-signals:
			e.action = show
		case e = <-events:
		}
		pid := 0
		if terminal != nil {
			pid = terminal.Process.Pid
		}
		if !e.next(pid) {
			if terminal != nil && e.action != exited {
				if err := terminal.Process.Signal(syscall.SIGTERM); err != nil {
					log.Print(err)
				}
			}
			terminal = nil
			continue
		}
		if terminal != nil {
			continue
		}
		cmd := exec.Command("xfce4-terminal", "--disable-server", "--title=Agent Viewer", "--geometry=88x29", "-x", filepath.Join(home, ".local/bin/agent-bridge"), "watch")
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			log.Print(err)
			continue
		}
		terminal = cmd
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			_ = cmd.Wait()
			cancel()
			events <- event{exited, cmd.Process.Pid}
		}()
		watchMinimize(ctx, cmd.Process.Pid, events)
	}
}
