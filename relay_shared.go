package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const relaySharedPath = "handoffs/pc-epms/2026-12-07/status.json"
const relaySharedLimit = 16 << 10

var relayIdentifier = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,95}$")

type relayTask struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Owner  string `json:"owner"`
	JobID  string `json:"job_id"`
	Result string `json:"result"`
}

type relayShared struct {
	Version   int         `json:"version"`
	RequestID string      `json:"request_id"`
	Tasks     []relayTask `json:"tasks"`
}

func relayText(s string, max int) bool {
	return len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (s relayShared) validate() error {
	if s.Version != 1 || !relayIdentifier.MatchString(s.RequestID) || len(s.Tasks) != 3 {
		return errors.New("invalid shared status header")
	}
	seen := map[string]bool{}
	for _, t := range s.Tasks {
		switch t.Name {
		case "pc-dec07-carl", "pc-dec07-status", "pc-dec07-pairing":
		default:
			return errors.New("unknown shared task name")
		}
		if seen[t.Name] || strings.TrimSpace(t.Owner) == "" || !relayText(t.Owner, 120) || !relayText(t.Result, 1024) || (t.JobID != "" && !relayIdentifier.MatchString(t.JobID)) {
			return errors.New("invalid shared task fields")
		}
		seen[t.Name] = true
		switch t.State {
		case "sent":
			if t.JobID != "" {
				return errors.New("sent task already has job ID")
			}
		case "picked_up":
			if t.JobID == "" {
				return errors.New("picked-up task lacks job ID")
			}
		case "blocked", "done":
			if strings.TrimSpace(t.Result) == "" || (t.State == "done" && t.JobID == "") {
				return errors.New("missing task outcome or job identity")
			}
		default:
			return errors.New("invalid shared task state")
		}
	}
	return nil
}

func fetchRelayShared(ctx context.Context, sha string, fetch func(context.Context, string) ([]byte, error)) (*relayShared, error) {
	raw, err := fetch(ctx, "git/blobs/"+sha)
	if err != nil {
		return nil, err
	}
	var blob struct {
		SHA, Encoding string
		Size          int
		Content       []byte
	}
	if len(raw) > 2*relaySharedLimit+1024 || json.Unmarshal(raw, &blob) != nil || blob.SHA != sha || blob.Encoding != "base64" || blob.Size > relaySharedLimit || len(blob.Content) != blob.Size {
		return nil, errors.New("invalid GitHub shared status blob")
	}
	var s relayShared
	if err := json.Unmarshal(blob.Content, &s); err != nil {
		return nil, errors.New("invalid shared status JSON")
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Claim only an existing bridge job. A saved receipt wins on replay even if
// the operator subsequently archives the local job.
func relayClaim(request, name string, out io.Writer) error {
	path, err := relayStatePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := pipeCheckDir(dir); err != nil {
		return err
	}
	return withModelLock(dir, func() error {
		s, err := readRelayState(path)
		if err != nil {
			return err
		}
		if s.Shared == nil || s.Shared.RequestID != request {
			return errors.New("no matching synced request")
		}
		for _, task := range s.Shared.Tasks {
			if task.Name != name {
				continue
			}
			receipt := filepath.Join(dir, "claim-"+request+"."+name)
			b, err := os.ReadFile(receipt)
			var id string
			if err == nil {
				id = string(b)
				if !relayIdentifier.MatchString(id) {
					return errors.New("invalid saved relay claim")
				}
			} else if os.IsNotExist(err) {
				id, err = relayExistingJob(task)
				if err != nil {
					return err
				}
				// Use the same private directory and atomic-rename convention as sync.
				f, err := os.CreateTemp(dir, ".claim-")
				if err != nil {
					return err
				}
				defer os.Remove(f.Name())
				_, err = io.WriteString(f, id)
				if err == nil {
					err = f.Sync()
				}
				closeErr := f.Close()
				if err != nil {
					return err
				}
				if closeErr != nil {
					return closeErr
				}
				if err = os.Rename(f.Name(), receipt); err != nil {
					return err
				}
			} else {
				return err
			}
			if task.JobID != "" && task.JobID != id {
				return errors.New("published ID conflicts with saved claim")
			}
			if err := pipeSyncDir(dir); err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(map[string]string{"request_id": request, "name": name, "job_id": id})
		}
		return errors.New("no matching synced lane")
	})
}

func relayExistingJob(task relayTask) (string, error) {
	if task.JobID != "" {
		j, err := readJob(task.JobID)
		if err != nil {
			return "", err
		}
		if j.ID != task.JobID || j.Name != task.Name || j.Role != "epm" {
			return "", errors.New("published job does not match local lane")
		}
		return j.ID, nil
	}
	r, err := root()
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(filepath.Join(r, "jobs"))
	if err != nil {
		return "", err
	}
	var found string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		j, err := readJob(e.Name())
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if j.Name != task.Name || j.Role != "epm" {
			continue
		}
		if j.ID != e.Name() || !relayIdentifier.MatchString(j.ID) || found != "" {
			return "", errors.New("ambiguous or invalid local job identity")
		}
		found = j.ID
	}
	if found == "" {
		return "", fmt.Errorf("no existing EPM job named %s", task.Name)
	}
	return found, nil
}
