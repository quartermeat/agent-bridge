package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const relayRepository = "quartermeat/agent-relay"
const relayHistory = 64

var relaySHA = regexp.MustCompile("^[0-9a-f]{40}$")
var relayFilename = regexp.MustCompile("^messages/([0-9]{4}-[0-9]{2}-[0-9]{2})-([0-9]{2})-([a-z0-9]+)-([a-z0-9]+)-[a-z0-9][a-z0-9_-]*[.]md$")

type relayMessage struct {
	Path string `json:"path"`
	From string `json:"from"`
	To   string `json:"to"`
	Blob string `json:"blob"`
	URL  string `json:"url"`
}

type relayState struct {
	inbound       []relayMessage // full incoming tree for routing before truncating the public history
	IndexVersion  int            `json:"index_version,omitempty"`
	Shared        *relayShared   `json:"shared_status,omitempty"`
	SharedURL     string         `json:"shared_status_url,omitempty"`
	Commit        string         `json:"commit,omitempty"`
	CheckedAt     time.Time      `json:"checked_at"`
	LastSuccess   *time.Time     `json:"last_success,omitempty"`
	Error         string         `json:"error,omitempty"`
	Total         int            `json:"total"`
	LatestInbound *relayMessage  `json:"latest_termux_to_pc,omitempty"`
	Messages      []relayMessage `json:"messages,omitempty"`
}

// Carl's supervision context contains only validated identifiers and a fixed
// lookup command. No remote message body or free-form filename enters it.
type relayReference struct {
	ID         string `json:"id"`
	Blob       string `json:"blob"`
	Lookup     string `json:"lookup"`
	StatusFile string `json:"status_file"`
}

func relayStatePath() (string, error) {
	r, err := root()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(r, "relay", "status.json"))
}

func readRelayState(path string) (relayState, error) {
	var s relayState
	f, err := os.Open(path)
	if err != nil {
		return s, err
	}
	defer f.Close()
	const limit = 256 << 10
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return s, err
	}
	if len(b) > limit {
		return s, errors.New("relay state exceeds size limit")
	}
	err = json.Unmarshal(b, &s)
	if err == nil && s.Shared != nil {
		err = s.Shared.validate()
	}
	return s, err
}

func saveRelayState(path string, s relayState) error {
	dir := filepath.Dir(path)
	// The sync lock serializes writers, including recovery from a partial temp.
	tmp := path + ".tmp"
	f, err := pipeOpenSafe(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(s); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return pipeSyncDir(dir)
}

func relayAttentionReferences() (*relayReference, string) {
	path, err := relayStatePath()
	if err != nil {
		return nil, ""
	}
	s, err := readRelayState(path)
	if err != nil {
		return nil, ""
	}
	ref := s.inboundReference()
	if ref != nil {
		ref.StatusFile = path
	}
	if s.Shared != nil {
		return ref, path
	}
	return ref, ""
}

func (s relayState) inboundReference() *relayReference {
	if s.LatestInbound == nil {
		return nil
	}
	m := s.LatestInbound
	parts := relayFilename.FindStringSubmatch(m.Path)
	if parts == nil || parts[3] != "termux" || parts[4] != "pc" || !relaySHA.MatchString(m.Blob) {
		return nil
	}
	return &relayReference{ID: parts[1] + "-" + parts[2], Blob: m.Blob, Lookup: "agent-bridge relay status"}
}

func relayCommand(args []string, out io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "inbox", "take", "pass":
			return relayIntakeCommand(args, out)
		case "brief":
			if len(args) == 3 {
				return relayOwnerBrief(args[1], args[2], os.Stdin, out)
			}
		case "read":
			if len(args) == 2 {
				return relayIntakeReadMessage(args[1], out)
			}
		}
	}
	if len(args) == 3 && args[0] == "claim" {
		return relayClaim(args[1], args[2], out)
	}
	if len(args) != 1 || (args[0] != "sync" && args[0] != "status") {
		return errors.New("usage: agent-bridge relay sync|status|inbox|brief ID REPO|read ID|take ID [EPM_ID]|pass ID [EPM_ID]|claim REQUEST NAME")
	}
	path, err := relayStatePath()
	if err != nil {
		return err
	}
	if args[0] == "status" {
		s, err := readRelayState(path)
		if os.IsNotExist(err) {
			return errors.New("relay has not synced yet")
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(s)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := pipeCheckDir(dir); err != nil {
		return err
	}
	return withModelLock(dir, func() error {
		s, err := readRelayState(path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		previous := s
		next, pollErr := pollRelay(ctx, s, relayAPI)
		now := time.Now().UTC()
		if pollErr != nil {
			s.Error = pollErr.Error()
		} else {
			s = next
			s.LastSuccess = &now
			s.Error = ""
		}
		s.CheckedAt = now
		if pollErr == nil {
			if err := relayIntakeTick(s, &previous, os.Stderr); err != nil {
				return err
			}
		}
		if err := saveRelayState(path, s); err != nil {
			return err
		}
		summary := struct {
			Commit string `json:"commit,omitempty"`
			Total  int    `json:"total"`
			Latest string `json:"latest_termux_to_pc_id,omitempty"`
			Error  string `json:"error,omitempty"`
		}{Commit: s.Commit, Total: s.Total, Error: s.Error}
		if ref := s.inboundReference(); ref != nil {
			summary.Latest = ref.ID
		}
		if err := json.NewEncoder(out).Encode(summary); err != nil {
			return err
		}
		return pollErr
	})
}

func relayAPI(ctx context.Context, endpoint string) ([]byte, error) {
	resource := "repos/" + relayRepository
	if endpoint != "" {
		resource += "/" + endpoint
	}
	cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", "--method", "GET", resource)
	const limit = 4 << 20
	out := &cappedWriter{Limit: limit + 1}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("GitHub relay read failed (%v); check gh authentication and repository access", err)
	}
	if out.Len() > limit {
		return nil, errors.New("GitHub relay response exceeds size limit")
	}
	return out.Bytes(), nil
}

func relayCheckPrivate(ctx context.Context, fetch func(context.Context, string) ([]byte, error)) error {
	meta, err := fetch(ctx, "")
	if err != nil {
		return err
	}
	var repo struct {
		FullName   string `json:"full_name"`
		Private    bool
		Visibility string
	}
	if json.Unmarshal(meta, &repo) != nil || repo.FullName != relayRepository || !repo.Private || repo.Visibility != "private" {
		return errors.New("GitHub relay repository privacy could not be verified")
	}
	return nil
}

func pollRelay(ctx context.Context, prev relayState, fetch func(context.Context, string) ([]byte, error)) (relayState, error) {
	if err := relayCheckPrivate(ctx, fetch); err != nil {
		return prev, err
	}
	var ref struct{ Object struct{ SHA string } }
	b, err := fetch(ctx, "git/ref/heads/main")
	if err != nil {
		return prev, err
	}
	if json.Unmarshal(b, &ref) != nil || !relaySHA.MatchString(ref.Object.SHA) {
		return prev, errors.New("invalid GitHub main reference")
	}
	commit := ref.Object.SHA
	if commit == prev.Commit && prev.LastSuccess != nil && prev.IndexVersion == 1 {
		return prev, nil
	}
	b, err = fetch(ctx, "git/trees/"+commit+"?recursive=1")
	if err != nil {
		return prev, err
	}
	var tree struct {
		Truncated *bool
		Tree      []struct{ Path, Type, Mode, SHA string }
	}
	if json.Unmarshal(b, &tree) != nil || tree.Truncated == nil || *tree.Truncated || tree.Tree == nil {
		return prev, errors.New("incomplete GitHub relay tree")
	}
	s := relayState{Commit: commit, IndexVersion: 1}
	for _, e := range tree.Tree {
		if e.Path == relaySharedPath {
			if e.Type != "blob" || e.Mode != "100644" || !relaySHA.MatchString(e.SHA) || s.Shared != nil {
				return prev, errors.New("invalid relay shared status entry")
			}
			shared, err := fetchRelayShared(ctx, e.SHA, fetch)
			if err != nil {
				return prev, err
			}
			s.Shared = shared
			s.SharedURL = "https://github.com/" + relayRepository + "/blob/" + commit + "/" + relaySharedPath
			continue
		}
		if e.Type != "blob" || (e.Mode != "100644" && e.Mode != "100755") || len(e.Path) > 255 || !strings.HasPrefix(e.Path, "messages/") {
			continue
		}
		parts := relayFilename.FindStringSubmatch(e.Path)
		if parts == nil {
			continue
		}
		if _, err := time.Parse("2006-01-02", parts[1]); err != nil {
			continue
		}
		if !relaySHA.MatchString(e.SHA) {
			return prev, errors.New("invalid GitHub relay blob reference")
		}
		m := relayMessage{Path: e.Path, From: parts[3], To: parts[4], Blob: e.SHA, URL: "https://github.com/" + relayRepository + "/blob/" + commit + "/" + e.Path}
		s.Messages = append(s.Messages, m)
		if m.From == "termux" && m.To == "pc" {
			s.inbound = append(s.inbound, m)
		}
		if m.From == "termux" && m.To == "pc" && (s.LatestInbound == nil || m.Path > s.LatestInbound.Path) {
			s.LatestInbound = &m
		}
	}
	sort.Slice(s.Messages, func(i, j int) bool { return s.Messages[i].Path > s.Messages[j].Path })
	s.Total = len(s.Messages)
	if s.Total > relayHistory {
		s.Messages = s.Messages[:relayHistory]
	}
	return s, nil
}
