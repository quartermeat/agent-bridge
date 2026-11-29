package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type captainPipeWriter struct {
	header http.Header
	writer *io.PipeWriter
}

func (w *captainPipeWriter) Header() http.Header         { return w.header }
func (w *captainPipeWriter) Write(b []byte) (int, error) { return w.writer.Write(b) }
func (w *captainPipeWriter) WriteHeader(int)             {}
func (w *captainPipeWriter) Flush()                      {}

func TestCaptainOverlayPageAndHealth(t *testing.T) {
	dir := t.TempDir()
	if err := captainStreamWrite(dir, 1, "log", "ready"); err != nil {
		t.Fatal(err)
	}
	h := captainOverlayHandler(dir)
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest("GET", "/", nil))
	if page.Code != 200 || !strings.Contains(page.Header().Get("Content-Type"), "text/html") || !strings.Contains(page.Body.String(), "CAPTAIN (AI)") || strings.Contains(page.Body.String(), "https://") {
		t.Fatal(page.Code, page.Body.String())
	}
	health := httptest.NewRecorder()
	h.ServeHTTP(health, httptest.NewRequest("GET", "/healthz", nil))
	var body struct {
		OK   bool   `json:"ok"`
		Feed string `json:"feed"`
		Last string `json:"last_event_ts"`
	}
	if err := json.Unmarshal(health.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || body.Feed != captainFeedPath(dir) || body.Last == "" {
		t.Fatal(body)
	}
}

func TestCaptainOverlaySSEBacklogAppendAndRotation(t *testing.T) {
	dir := t.TempDir()
	if err := captainStreamWrite(dir, 1, "log", "first"); err != nil {
		t.Fatal(err)
	}
	pipeReader, pipeWriter := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer pipeReader.Close()
	writer := &captainPipeWriter{header: make(http.Header), writer: pipeWriter}
	done := make(chan struct{})
	go func() {
		captainOverlayHandler(dir).ServeHTTP(writer, httptest.NewRequest("GET", "/events", nil).WithContext(ctx))
		_ = pipeWriter.Close()
		close(done)
	}()
	reader := bufio.NewReader(pipeReader)
	read := func(want string) {
		t.Helper()
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(line, want) {
			t.Fatalf("got %q, want %q", line, want)
		}
		_, _ = reader.ReadString('\n')
	}
	read("first")
	if err := captainStreamWrite(dir, 1, "tool", "move"); err != nil {
		t.Fatal(err)
	}
	read("move")
	// Replacing the feed must reset the tail offset.
	// Force inode replacement, as the writer's size-triggered rotation does.
	if err := os.Rename(captainFeedPath(dir), captainFeedPath(dir)+".1"); err != nil {
		t.Fatal(err)
	}
	if err := captainStreamWrite(dir, 3, "log", "new file"); err != nil {
		t.Fatal(err)
	}
	read("new file")
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not stop")
	}
}
