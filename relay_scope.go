package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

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
	return relayRecordOwnerReview(id, out, func(t *relayIntakeTicket) error {
		t.Brief, t.Project = brief, repo
		return nil
	})
}

type relayAssignment struct {
	reviewOnly bool
	Project    string `json:"project,omitempty"`
	Brief      string `json:"brief,omitempty"`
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
		return errors.New("phone-originated jobs cannot delegate")
	}
	return nil
}

// Legacy commission jobs can survive an upgrade, including in the launcher's
// pending spool. Follow both registry links because the launcher records its
// own identity in SpawnedBy after preserving the parent in RequestedBy.
var relayRegistryID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}-[0-9]+$`)

func relayCheckDelegation(j Job) error {
	state, err := root()
	if err != nil {
		return err
	}
	visited := make(map[string]bool)
	var visit func(Job) error
	visit = func(job Job) error {
		if visited[job.ID] {
			return nil
		}
		visited[job.ID] = true
		if strings.HasPrefix(job.Name, "relay-intake-") && job.Cwd == filepath.Join(state, "relay", "intake", job.Name) ||
			strings.HasPrefix(job.Name, "phone-launch-") && job.Cwd == filepath.Join(state, "auth", "requests", strings.TrimPrefix(job.Name, "phone-launch-")) {
			return errors.New("phone-originated jobs cannot delegate")
		}
		for _, p := range []*Spawner{job.RequestedBy, job.SpawnedBy} {
			if p == nil || !relayRegistryID.MatchString(p.AgentID) && !strings.HasPrefix(p.AgentID, phoneJobPrefix) {
				continue
			}
			parent, err := readJob(p.AgentID)
			if err != nil || parent.ID != p.AgentID {
				return errors.New("unable to verify parent job")
			}
			if err = visit(parent); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(j)
}
