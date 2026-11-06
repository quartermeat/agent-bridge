package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type telegramTransport func(*http.Request) (*http.Response, error)

func (f telegramTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func telegramFixture(t *testing.T, paired bool) (telegramConfig, *[]string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGENT_BRIDGE_STATE_DIR", filepath.Join(home, "state"))
	t.Setenv("AGENT_BRIDGE_SPOOL_DIR", filepath.Join(home, "spool"))
	dir := filepath.Join(home, ".config", "agent-bridge")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	body := "TELEGRAM_BOT_TOKEN=secret-token\n"
	c := telegramConfig{Token: "secret-token", Wait: 30 * time.Minute, Quiet: 30 * time.Minute, Repeat: 2 * time.Hour}
	if paired {
		body += "TELEGRAM_CHAT_ID=123\n"
		c.ChatID = 123
	}
	if e := os.WriteFile(filepath.Join(dir, "telegram.env"), []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
	messages := []string{}
	telegramHTTPClient = &http.Client{Transport: telegramTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var m struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(b, &m)
			messages = append(messages, m.Text)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)), Header: make(http.Header)}, nil
	})}
	t.Cleanup(func() { telegramHTTPClient = &http.Client{Timeout: 40 * time.Second} })
	return c, &messages
}
func TestTelegramConfigPermissionsAndRedaction(t *testing.T) {
	c, m := telegramFixture(t, true)
	if _, e := telegramLoadConfig(); e != nil {
		t.Fatal(e)
	}
	b := telegramBotFrom(c)
	if e := b.send(context.Background(), 123, "here is secret-token", nil); e != nil {
		t.Fatal(e)
	}
	if len(*m) != 1 || strings.Contains((*m)[0], "secret-token") {
		t.Fatalf("token leaked: %v", *m)
	}
	p, _ := telegramEnvPath()
	if e := os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := telegramLoadConfig(); e == nil || strings.Contains(e.Error(), "secret-token") {
		t.Fatalf("permission failure: %v", e)
	}
	telegramHTTPClient = &http.Client{Transport: telegramTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("secret-token network failure") })}
	b.client = telegramHTTPClient
	if e := b.send(context.Background(), 123, "hi", nil); e == nil || strings.Contains(e.Error(), "secret-token") {
		t.Fatalf("network failure: %v", e)
	}
}
func TestTelegramAllowedAndForeign(t *testing.T) {
	c, m := telegramFixture(t, true)
	s, _ := telegramReadState()
	v := telegramServer{c: c, b: telegramBotFrom(c), s: s, queue: make(chan telegramUpdate, 2)}
	foreign := telegramUpdate{UpdateID: 1, Message: &struct {
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		Text string `json:"text"`
	}{Text: "foreign"}}
	foreign.Message.Chat.ID = 999
	if e := v.receive(context.Background(), foreign); e != nil {
		t.Fatal(e)
	}
	if len(v.queue) != 0 || len(*m) != 0 {
		t.Fatal("foreign chat accepted")
	}
	allowed := foreign
	allowed.UpdateID = 2
	allowed.Message = &struct {
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		Text string `json:"text"`
	}{Text: "hello"}
	allowed.Message.Chat.ID = 123
	if e := v.receive(context.Background(), allowed); e != nil {
		t.Fatal(e)
	}
	if len(v.queue) != 1 || v.s.UserAt.IsZero() || v.s.Offset != 3 {
		t.Fatalf("allowed state: %+v", v.s)
	}
}
func TestTelegramPairOnce(t *testing.T) {
	c, m := telegramFixture(t, false)
	s, _ := telegramReadState()
	code := "12345678"
	hash := sha256.Sum256([]byte(code))
	s.PairHash = hex.EncodeToString(hash[:])
	s.PairUntil = time.Now().Add(time.Minute)
	v := telegramServer{c: c, b: telegramBotFrom(c), s: s, queue: make(chan telegramUpdate, 2)}
	u := telegramUpdate{UpdateID: 1, Message: &struct {
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		Text string `json:"text"`
	}{Text: code}}
	u.Message.Chat.ID = 456
	if e := v.receive(context.Background(), u); e != nil {
		t.Fatal(e)
	}
	loaded, e := telegramLoadConfig()
	if e != nil || loaded.ChatID != 456 || len(*m) != 1 {
		t.Fatalf("pair: %+v %v %v", loaded, e, *m)
	}
	u.Message.Chat.ID = 789
	u.UpdateID = 2
	if e := v.receive(context.Background(), u); e != nil {
		t.Fatal(e)
	}
	loaded, _ = telegramLoadConfig()
	if loaded.ChatID != 456 || len(v.queue) != 0 {
		t.Fatal("pair reused")
	}
}
func TestTelegramNudgeTimingAndRestriction(t *testing.T) {
	_, m := telegramFixture(t, true)
	home, _ := os.UserHomeDir()
	if e := os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0700); e != nil {
		t.Fatal(e)
	}
	dir, _ := scheduleDir()
	if e := os.MkdirAll(filepath.Join(dir, "pending"), 0700); e != nil {
		t.Fatal(e)
	}
	id := "schedule-abcdef012345abcdef012345"
	p := schedulePendingPath(dir, id)
	item := schedulePending{ID: id, Status: "pending", Action: "add", Entry: scheduleEntry{ID: "daily", Description: "check approvals", Command: []string{"/bin/true"}}}
	b, _ := json.Marshal(item)
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
	old := time.Now().Add(-40 * time.Minute)
	_ = os.Chtimes(p, old, old)
	if e := telegramNudge(nil); e != nil {
		t.Fatal(e)
	}
	if len(*m) != 1 {
		t.Fatalf("nudges=%d", len(*m))
	}
	if e := telegramNudge(nil); e != nil {
		t.Fatal(e)
	}
	if len(*m) != 1 {
		t.Fatal("repeat nudge")
	}
	s, _ := telegramReadState()
	statePath, _ := telegramStatePath()
	_ = os.Remove(filepath.Join(filepath.Dir(statePath), "nudges.json"))
	s.UserAt = time.Now()
	_ = telegramWriteState(s)
	if e := telegramNudge(nil); e != nil {
		t.Fatal(e)
	}
	if len(*m) != 1 {
		t.Fatal("nudged after recent user activity")
	}
	for _, v := range []string{"publish site", "payment", "credential rotation", "claude-deep"} {
		if !telegramRestricted(v) {
			t.Fatal(v)
		}
	}
}
