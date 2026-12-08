package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A local brief gives the EPM project-specific design inputs even when the
// owner has time to answer but wants another agent to manage the assignment.
func relayOwnerBrief(id, repo string, in io.Reader, out io.Writer) error {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	repo, err = filepath.EvalSymlinks(repo)
	if err != nil {
		return err
	}
	if err = spawnRepoRule(repo); err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(in, 8193))
	if err != nil {
		return err
	}
	brief := strings.TrimSpace(string(b))
	if brief == "" || len(b) > 8192 {
		return errors.New("provide 1–8192 bytes of project scope on stdin")
	}
	path, err := relayIntakePath()
	if err != nil {
		return err
	}
	return withModelLock(filepath.Dir(path), func() error {
		state, err := relayIntakeRead(path)
		if err != nil {
			return err
		}
		for i := range state.Tickets {
			t := &state.Tickets[i]
			if t.ID != id {
				continue
			}
			if t.State != "owner_wait" && t.State != "notify_pending" {
				return errors.New("owner response window has closed")
			}
			t.Brief, t.Project = brief, repo
			t.State = "owner_wait"
			t.Deadline = time.Time{}
			if err := relayIntakeSave(path, state); err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(*t)
		}
		return errors.New("unknown relay ticket")
	})
}

type relayAssignment struct {
	reviewOnly bool
	Project    string `json:"project,omitempty"`
	Brief      string `json:"brief,omitempty"`
}

func relayLocalAssignment(id string) (relayAssignment, error) {
	path, err := relayIntakePath()
	if err != nil {
		return relayAssignment{}, err
	}
	state, err := relayIntakeRead(path)
	if os.IsNotExist(err) {
		return relayAssignment{}, nil
	}
	if err != nil {
		return relayAssignment{}, err
	}
	for _, t := range state.Tickets {
		if t.ID == id {
			return relayAssignment{Project: t.Project, Brief: t.Brief}, nil
		}
	}
	return relayAssignment{}, nil
}

func (s *harnessSession) relayToolScope(name string, a map[string]string) error {
	if s.RelayAssignment == nil {
		return nil
	}
	if s.RelayAssignment.reviewOnly && (name == "spawn_agent" || name == "read_job" || name == "wait_job" || name == "list_jobs") {
		return errors.New("this design worker returns its review to the supervising EPM")
	}
	switch name {
	case "read_file", "list_files", "grep", "search":
		target, _, err := harnessPath(s.Cwd, a["path"], false)
		if err != nil {
			return err
		}
		target, err = filepath.EvalSymlinks(target)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(s.Cwd, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return errors.New("read within the private commission directory")
		}
	case "read_job", "wait_job":
		j, err := readJob(a["id"])
		if err != nil {
			return err
		}
		if !(j.SpawnedBy != nil && j.SpawnedBy.AgentID == s.JobID || j.RequestedBy != nil && j.RequestedBy.AgentID == s.JobID) {
			return errors.New("select a worker of this commission")
		}
	case "spawn_agent":
		if a["task_file"] != "" || a["detail"] != "" {
			return errors.New("use inline worker assignments for relay work")
		}
		repo, _, err := harnessPath(s.Cwd, a["repo"], false)
		if err != nil {
			return err
		}
		if s.RelayAssignment.Project != "" {
			if repo != s.RelayAssignment.Project {
				return errors.New("worker repo differs from the local owner brief")
			}
			return nil
		}
		// Without a selected implementation repo the EPM can still delegate
		// a design review in an isolated documentation worktree.
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		if repo != filepath.Join(home, "work", "agent-bridge") || a["role"] != "epm" || a["agent"] != "carl" {
			return errors.New("use a local Carl design worker in ~/work/agent-bridge, or the project in the owner brief")
		}
		path := fmt.Sprintf("docs/tasks/%s-design.md", filepath.Base(s.Cwd))
		a["owns"] = relayList(path)
		a["avoid"] = relayList("run_command", "commands")
	}
	return nil
}

func relayList(items ...string) string { b, _ := json.Marshal(items); return string(b) }
