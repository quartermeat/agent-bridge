package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const captainFeedLimit = 5 << 20

type captainEvent struct {
	V    int    `json:"v"`
	TS   string `json:"ts"`
	Turn int    `json:"turn"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

func captainFeedPath(stateDir string) string {
	return filepath.Join(stateDir, "captain", "stream.jsonl")
}

func captainStreamWrite(stateDir string, turn int, kind, message string) error {
	path := captainFeedPath(stateDir)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// The Captain and its MCP child both write this file.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	message = strings.TrimSpace(message)
	if len(message) > 500 {
		message = message[:500] + "…"
	}
	b, err := json.Marshal(captainEvent{1, time.Now().UTC().Format(time.RFC3339Nano), turn, kind, message})
	if err != nil {
		return err
	}
	if info, err := os.Stat(path); err == nil && info.Size()+int64(len(b)+1) > captainFeedLimit {
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s\n", b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func captainStreamEmit(stateDir string, turn int, kind, message string) {
	if err := captainStreamWrite(stateDir, turn, kind, message); err != nil {
		log.Printf("captain stream: %v", err)
	}
}

func captainStreamTurn(stateDir string) int {
	if b, err := os.ReadFile(filepath.Join(stateDir, "captain", "turn")); err == nil {
		var turn int
		if _, err := fmt.Sscanf(string(b), "%d", &turn); err == nil {
			return turn
		}
	}
	f, err := os.Open(captainFeedPath(stateDir))
	if err != nil {
		return 0
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	turn := 0
	for s.Scan() {
		var e captainEvent
		if json.Unmarshal(s.Bytes(), &e) == nil && e.Kind == "turn_start" {
			turn = e.Turn
		}
	}
	return turn
}

func captainStreamSetTurn(stateDir string, turn int) {
	path := filepath.Join(stateDir, "captain", "turn")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		log.Printf("captain stream: %v", err)
		return
	}
	if err := os.WriteFile(path, []byte(fmt.Sprint(turn)), 0600); err != nil {
		log.Printf("captain stream: %v", err)
	}
}

func captainToolSummary(name string, raw json.RawMessage) string {
	var args map[string]any
	_ = json.Unmarshal(raw, &args)
	keys := map[string][]string{
		"move": {"direction", "seconds", "sprint"}, "move_to": {"x", "y", "stop_m"},
		"turn": {"yaw_deg", "pitch_deg"}, "look_at": {"x", "y", "z"},
		"key": {"key", "hold_ms"}, "click": {"button", "hold_ms"},
		"mouse_look": {"dx", "dy"}, "find": {"name"}, "inspect": {"id"},
	}
	parts := []string{name}
	for _, key := range keys[name] {
		if value, ok := args[key]; ok {
			s := fmt.Sprint(value)
			if len(s) > 30 {
				s = s[:30] + "…"
			}
			parts = append(parts, key+"="+s)
		}
	}
	return strings.Join(parts, " ")
}
