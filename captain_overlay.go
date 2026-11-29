package main

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed overlay/index.html
var captainOverlayAssets embed.FS

func captainOverlayCommand(args []string) error {
	f := flag.NewFlagSet("captain-overlay", flag.ContinueOnError)
	addr := f.String("addr", "127.0.0.1:8095", "Listen address")
	stateDir := f.String("state-dir", "", "Bridge state directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage: agent-bridge captain-overlay [--addr 127.0.0.1:8095] [--state-dir DIR]")
	}
	if *stateDir == "" {
		var err error
		*stateDir, err = root()
		if err != nil {
			return err
		}
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	server := &http.Server{Handler: captainOverlayHandler(*stateDir), ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	fmt.Printf("Captain overlay: http://%s/\n", listener.Addr())
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func captainOverlayHandler(stateDir string) http.Handler {
	feed := captainFeedPath(stateDir)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		b, err := captainOverlayAssets.ReadFile("overlay/index.html")
		if err != nil {
			http.Error(w, "overlay unavailable", 500)
			return
		}
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", 405)
			return
		}
		var last string
		for _, line := range captainReadLines(feed) {
			var e captainEvent
			if json.Unmarshal([]byte(line), &e) == nil {
				last = e.TS
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "feed": feed, "last_event_ts": last})
	})
	mux.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", 405)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "stream unavailable", 500)
			return
		}
		var fileInfo os.FileInfo
		var offset int64
		if info, err := os.Stat(feed); err == nil {
			fileInfo = info
			offset = info.Size()
		}
		lines := captainReadLines(feed)
		if len(lines) > 20 {
			lines = lines[len(lines)-20:]
		}
		for _, line := range lines {
			captainSendSSE(w, line)
		}
		flusher.Flush()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				info, err := os.Stat(feed)
				if err != nil {
					fileInfo = nil
					offset = 0
					continue
				}
				if fileInfo == nil || !os.SameFile(fileInfo, info) || info.Size() < offset {
					offset = 0
				}
				fileInfo = info
				f, err := os.Open(feed)
				if err != nil {
					continue
				}
				if _, err := f.Seek(offset, io.SeekStart); err != nil {
					_ = f.Close()
					continue
				}
				reader := bufio.NewReader(f)
				sent := false
				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						break
					} // keep an incomplete line for the next poll
					offset += int64(len(line))
					line = strings.TrimSuffix(line, "\n")
					if json.Valid([]byte(line)) {
						captainSendSSE(w, line)
						sent = true
					}
				}
				_ = f.Close()
				if sent {
					flusher.Flush()
				}
			}
		}
	})
	return mux
}

func captainReadLines(path string) []string {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 4096), 1<<20)
	var lines []string
	for s.Scan() {
		if json.Valid(s.Bytes()) {
			lines = append(lines, s.Text())
		}
	}
	return lines
}

func captainSendSSE(w io.Writer, line string) { _, _ = fmt.Fprintf(w, "data: %s\n\n", line) }
