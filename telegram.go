package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Telegram uses only outbound HTTPS. Bot API errors and URLs are deliberately
// excluded from errors: the URL contains the credential.
type telegramConfig struct {
	Token  string
	ChatID int64
	Model  string
	Wait   time.Duration
	Quiet  time.Duration
	Repeat time.Duration
}
type telegramBot struct {
	token  string
	base   string
	client *http.Client
}
type telegramUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		Text string `json:"text"`
	} `json:"message"`
	Callback *struct {
		ID      string `json:"id"`
		Data    string `json:"data"`
		Message struct {
			Chat struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"message"`
	} `json:"callback_query"`
}
type telegramState struct {
	Offset    int64                `json:"offset"`
	Agent     string               `json:"agent"`
	Model     string               `json:"model,omitempty"`
	Session   string               `json:"session,omitempty"`
	Ollama    []harnessMessage     `json:"ollama,omitempty"`
	UserAt    time.Time            `json:"user_at,omitempty"`
	Nudges    map[string]time.Time `json:"nudges,omitempty"`
	Shown     map[string]bool      `json:"shown,omitempty"`
	PairHash  string               `json:"pair_hash,omitempty"`
	PairUntil time.Time            `json:"pair_until,omitempty"`
	PairTries int                  `json:"pair_tries,omitempty"`
}

var telegramHTTPClient = &http.Client{Timeout: 40 * time.Second}
var telegramBase = "https://api.telegram.org"
var telegramID = regexp.MustCompile(`^[0-9]+$`)

func telegramEnvPath() (string, error) {
	h, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(h, ".config", "agent-bridge", "telegram.env"), nil
}
func telegramLoadConfig() (telegramConfig, error) {
	p, e := telegramEnvPath()
	if e != nil {
		return telegramConfig{}, errors.New("Telegram configuration unavailable")
	}
	if e = privateRegular(p); e != nil {
		return telegramConfig{}, errors.New("telegram.env must be a regular 0600 file owned by the current user")
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return telegramConfig{}, errors.New("Telegram configuration unavailable")
	}
	c := telegramConfig{Wait: 30 * time.Minute, Quiet: 30 * time.Minute, Repeat: 2 * time.Hour}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return c, errors.New("invalid telegram.env")
		}
		v = strings.Trim(strings.TrimSpace(v), "\"'")
		switch strings.TrimSpace(k) {
		case "TELEGRAM_BOT_TOKEN":
			c.Token = v
		case "TELEGRAM_CHAT_ID":
			if !telegramID.MatchString(v) {
				return c, errors.New("invalid Telegram chat ID")
			}
			c.ChatID, e = strconv.ParseInt(v, 10, 64)
			if e != nil || c.ChatID <= 0 {
				return c, errors.New("invalid Telegram chat ID")
			}
		case "TELEGRAM_OLLAMA_MODEL":
			c.Model = v
		case "TELEGRAM_NUDGE_WAIT", "TELEGRAM_NUDGE_QUIET", "TELEGRAM_NUDGE_REPEAT":
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return c, errors.New("invalid Telegram nudge duration")
			}
			switch k {
			case "TELEGRAM_NUDGE_WAIT":
				c.Wait = d
			case "TELEGRAM_NUDGE_QUIET":
				c.Quiet = d
			case "TELEGRAM_NUDGE_REPEAT":
				c.Repeat = d
			}
		default:
			return c, errors.New("unknown telegram.env setting")
		}
	}
	if c.Token == "" || strings.ContainsAny(c.Token, "/ \t\r\n") {
		return c, errors.New("Telegram bot token missing or invalid")
	}
	return c, nil
}
func telegramSaveChat(id int64) error {
	p, e := telegramEnvPath()
	if e != nil {
		return errors.New("Telegram configuration unavailable")
	}
	if e = privateRegular(p); e != nil {
		return errors.New("telegram.env permissions changed")
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return errors.New("Telegram configuration unavailable")
	}
	lines := []string{}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "TELEGRAM_CHAT_ID=") {
			continue
		}
		lines = append(lines, line)
	}
	data := strings.TrimSpace(strings.Join(lines, "\n")) + "\nTELEGRAM_CHAT_ID=" + strconv.FormatInt(id, 10) + "\n"
	tmp, e := os.CreateTemp(filepath.Dir(p), ".telegram-env-")
	if e != nil {
		return errors.New("Telegram configuration update failed")
	}
	defer os.Remove(tmp.Name())
	if e = tmp.Chmod(0600); e == nil {
		_, e = tmp.WriteString(data)
	}
	if closeErr := tmp.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return errors.New("Telegram configuration update failed")
	}
	if e = os.Rename(tmp.Name(), p); e != nil {
		return errors.New("Telegram configuration update failed")
	}
	return nil
}
func telegramStatePath() (string, error) {
	r, e := root()
	if e != nil {
		return "", e
	}
	return filepath.Join(r, "telegram", "state.json"), nil
}
func telegramReadState() (telegramState, error) {
	p, e := telegramStatePath()
	if e != nil {
		return telegramState{}, e
	}
	s := telegramState{Agent: "ollama", Nudges: map[string]time.Time{}, Shown: map[string]bool{}}
	b, e := os.ReadFile(p)
	if errors.Is(e, os.ErrNotExist) {
		return s, nil
	}
	if e != nil {
		return s, e
	}
	if e = privateRegular(p); e != nil {
		return s, e
	}
	if e = json.Unmarshal(b, &s); e != nil {
		return s, errors.New("invalid Telegram state")
	}
	if s.Agent == "" {
		s.Agent = "ollama"
	}
	if s.Nudges == nil {
		s.Nudges = map[string]time.Time{}
	}
	if s.Shown == nil {
		s.Shown = map[string]bool{}
	}
	return s, nil
}
func telegramWriteState(s telegramState) error {
	p, e := telegramStatePath()
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	b, e := json.Marshal(s)
	if e != nil {
		return e
	}
	tmp, e := os.CreateTemp(filepath.Dir(p), ".state-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	if e = tmp.Chmod(0600); e == nil {
		_, e = tmp.Write(b)
	}
	if closeErr := tmp.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return os.Rename(tmp.Name(), p)
}
func (b telegramBot) call(ctx context.Context, method string, params any, out any) error {
	data, _ := json.Marshal(params)
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, b.base+"/bot"+b.token+"/"+method, bytes.NewReader(data))
	if e != nil {
		return errors.New("Telegram request setup failed")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := b.client.Do(req)
	if e != nil {
		return errors.New("Telegram request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Telegram HTTP %d", resp.StatusCode)
	}
	var body struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); e != nil || !body.OK {
		return errors.New("invalid Telegram response")
	}
	if out != nil && json.Unmarshal(body.Result, out) != nil {
		return errors.New("invalid Telegram result")
	}
	return nil
}
func (b telegramBot) updates(ctx context.Context, offset int64) ([]telegramUpdate, error) {
	var out []telegramUpdate
	e := b.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "allowed_updates": []string{"message", "callback_query"}}, &out)
	return out, e
}
func telegramOutbound(s string) string {
	lower := strings.ToLower(s)
	for _, bad := range []string{"/private/", "~/private", "skunk_wars", "skunk wars", "telegram_bot_token", "bot token", "api_key", "api key", "password", "credential", "authorization:", "bearer "} {
		if strings.Contains(lower, bad) {
			return "Reply withheld: sensitive content. Open the local session for details."
		}
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "Agent returned no message."
	}
	words := strings.Fields(s)
	if len(words) > 45 {
		s = strings.Join(words[:45], " ") + " …"
	}
	if len(s) > 3900 {
		s = s[:3900]
	}
	return s
}
func (b telegramBot) send(ctx context.Context, chat int64, message string, buttons any) error {
	if b.token != "" && strings.Contains(message, b.token) {
		message = "Reply withheld: sensitive content. Open the local session for details."
	}
	p := map[string]any{"chat_id": chat, "text": telegramOutbound(message)}
	if buttons != nil {
		p["reply_markup"] = buttons
	}
	return b.call(ctx, "sendMessage", p, nil)
}
func (b telegramBot) answer(ctx context.Context, id string) {
	_ = b.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id}, nil)
}
func telegramCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: agent-bridge telegram pair|send|serve|nudge|status")
	}
	switch args[0] {
	case "pair":
		return telegramPair(args[1:])
	case "send":
		return telegramSend(args[1:])
	case "serve":
		return telegramServe(args[1:])
	case "nudge":
		return telegramNudge(args[1:])
	case "status":
		return telegramStatus(args[1:])
	default:
		return errors.New("usage: agent-bridge telegram pair|send|serve|nudge|status")
	}
}
func telegramBotFrom(c telegramConfig) telegramBot {
	return telegramBot{token: c.Token, base: telegramBase, client: telegramHTTPClient}
}
func telegramPair(args []string) error {
	if len(args) != 0 {
		return errors.New("pair takes no arguments")
	}
	c, e := telegramLoadConfig()
	if e != nil {
		return e
	}
	if c.ChatID != 0 {
		return errors.New("Telegram already paired")
	}
	s, e := telegramReadState()
	if e != nil {
		return e
	}
	var b [8]byte
	if _, e = rand.Read(b[:]); e != nil {
		return e
	}
	code := fmt.Sprintf("%08d", int64(b[0])<<16|int64(b[1])<<8|int64(b[2]))
	h := sha256.Sum256([]byte(code))
	s.PairHash = hex.EncodeToString(h[:])
	s.PairUntil = time.Now().Add(10 * time.Minute)
	s.PairTries = 0
	if e = telegramWriteState(s); e != nil {
		return e
	}
	fmt.Println(code)
	return nil
}
func telegramSend(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: agent-bridge telegram send TEXT")
	}
	c, e := telegramLoadConfig()
	if e != nil {
		return e
	}
	if c.ChatID == 0 {
		return errors.New("Telegram is not paired")
	}
	return telegramBotFrom(c).send(context.Background(), c.ChatID, strings.Join(args, " "), nil)
}
func telegramStatus(args []string) error {
	if len(args) != 0 {
		return errors.New("status takes no arguments")
	}
	c, e := telegramLoadConfig()
	if e != nil {
		return e
	}
	s, e := telegramReadState()
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"paired": c.ChatID > 0, "agent": s.Agent, "model": s.Model, "user_at": s.UserAt, "offset": s.Offset})
}

type telegramServer struct {
	mu    sync.Mutex
	c     telegramConfig
	b     telegramBot
	s     telegramState
	busy  bool
	queue chan telegramUpdate
}

func (v *telegramServer) save() error { return telegramWriteState(v.s) }
func (v *telegramServer) receive(ctx context.Context, u telegramUpdate) error {
	v.mu.Lock()
	if u.UpdateID >= v.s.Offset {
		v.s.Offset = u.UpdateID + 1
	}
	chat := int64(0)
	text := ""
	if u.Message != nil {
		chat = u.Message.Chat.ID
		text = u.Message.Text
	}
	if u.Callback != nil {
		chat = u.Callback.Message.Chat.ID
	}
	if v.c.ChatID == 0 && u.Message != nil && v.s.PairHash != "" && v.s.PairTries < 10 && time.Now().Before(v.s.PairUntil) {
		h := sha256.Sum256([]byte(strings.TrimSpace(text)))
		if hex.EncodeToString(h[:]) == v.s.PairHash && chat > 0 {
			if e := telegramSaveChat(chat); e == nil {
				v.c.ChatID = chat
				v.s.PairHash = ""
				v.s.PairUntil = time.Time{}
				v.s.PairTries = 0
				_ = v.save()
				v.mu.Unlock()
				return v.b.send(ctx, chat, "Telegram paired.", nil)
			}
		}
		v.s.PairTries++
	}
	if chat != v.c.ChatID || chat == 0 {
		_ = v.save()
		v.mu.Unlock()
		return nil
	}
	v.s.UserAt = time.Now().UTC()
	queued := v.busy || len(v.queue) > 0
	_ = v.save()
	v.mu.Unlock()
	select {
	case v.queue <- u:
		if queued && u.Message != nil {
			return v.b.send(ctx, chat, "Queued. I’ll reply after the current turn.", nil)
		}
	default:
		if u.Message != nil {
			return v.b.send(ctx, chat, "Queue full. Please retry shortly.", nil)
		}
	}
	return nil
}
func (v *telegramServer) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case u := <-v.queue:
			v.mu.Lock()
			v.busy = true
			v.mu.Unlock()
			v.process(ctx, u)
			v.mu.Lock()
			v.busy = false
			v.mu.Unlock()
		}
	}
}
func (v *telegramServer) process(ctx context.Context, u telegramUpdate) {
	if u.Callback != nil {
		v.b.answer(ctx, u.Callback.ID)
		v.approval(ctx, u.Callback.Data)
		return
	}
	if u.Message == nil {
		return
	}
	msg := strings.TrimSpace(u.Message.Text)
	switch {
	case strings.HasPrefix(msg, "/agent "):
		parts := strings.Fields(msg)
		if len(parts) < 2 || len(parts) > 3 || parts[1] != "claude" && parts[1] != "codex" && parts[1] != "ollama" || len(parts) == 3 && parts[1] != "ollama" {
			_ = v.b.send(ctx, v.c.ChatID, "Use /agent claude|codex|ollama [model].", nil)
			return
		}
		v.mu.Lock()
		v.s.Agent = parts[1]
		v.s.Model = ""
		if len(parts) == 3 {
			v.s.Model = parts[2]
		}
		v.s.Session = ""
		v.s.Ollama = nil
		_ = v.save()
		v.mu.Unlock()
		_ = v.b.send(ctx, v.c.ChatID, "Using "+parts[1]+" in EPM mode.", nil)
		return
	case msg == "/new":
		v.mu.Lock()
		v.s.Session = ""
		v.s.Ollama = nil
		_ = v.save()
		v.mu.Unlock()
		_ = v.b.send(ctx, v.c.ChatID, "Fresh conversation started.", nil)
		return
	case msg == "/agents":
		s, e := collectSnapshot()
		if e != nil {
			_ = v.b.send(ctx, v.c.ChatID, "Monitor unavailable.", nil)
			return
		}
		v.mu.Lock()
		selected := v.s.Agent
		v.mu.Unlock()
		live := []string{}
		for _, a := range s.Agents {
			if a.ActivityState == "active" || a.ActivityState == "running_job" {
				live = append(live, a.Provider+": "+a.Name)
			}
		}
		if len(live) > 8 {
			live = live[:8]
		}
		reply := "Current: " + selected + ". Live: " + strings.Join(live, ", ")
		_ = v.b.send(ctx, v.c.ChatID, reply, nil)
		return
	case strings.HasPrefix(msg, "/"):
		_ = v.b.send(ctx, v.c.ChatID, "Commands: /agent, /agents, /new.", nil)
		return
	case msg == "":
		return
	}
	v.mu.Lock()
	agent, model, session, history := v.s.Agent, v.s.Model, v.s.Session, append([]harnessMessage(nil), v.s.Ollama...)
	v.mu.Unlock()
	turn, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	reply, newSession, newHistory, e := telegramTurn(turn, agent, model, session, history, msg, v.c.Model)
	if e != nil {
		_ = v.b.send(ctx, v.c.ChatID, "Agent turn failed. Check the local service log.", nil)
		return
	}
	v.mu.Lock()
	v.s.Session = newSession
	v.s.Ollama = newHistory
	_ = v.save()
	v.mu.Unlock()
	path, writeErr := telegramWriteReply(reply)
	if writeErr != nil {
		_ = v.b.send(ctx, v.c.ChatID, "Agent replied, but the local detail file could not be saved.", nil)
		return
	}
	_ = v.b.send(ctx, v.c.ChatID, telegramBriefReply(reply, path), nil)
}
func telegramServe(args []string) error {
	if len(args) != 0 {
		return errors.New("serve takes no arguments")
	}
	c, e := telegramLoadConfig()
	if e != nil {
		return e
	}
	s, e := telegramReadState()
	if e != nil {
		return e
	}
	v := &telegramServer{c: c, b: telegramBotFrom(c), s: s, queue: make(chan telegramUpdate, 32)}
	ctx := context.Background()
	go v.worker(ctx)
	for {
		v.mu.Lock()
		offset := v.s.Offset
		v.mu.Unlock()
		updates, e := v.b.updates(ctx, offset)
		if e != nil {
			time.Sleep(5 * time.Second)
			continue
		}
		for _, u := range updates {
			_ = v.receive(ctx, u)
		}
		if v.c.ChatID > 0 {
			_ = v.showPending(ctx)
		}
	}
}
