package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
	"time"
)

// Attention reports contain only bridge-generated identifiers and fixed codes.
// Hook details, job names, errors, and stderr are never sent to the model.
type attentionIncident struct {
	Key     string `json:"key"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Action  string `json:"action"`
	JobID   string `json:"job_id,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
}

type attentionAgent struct {
	RelayOffers []string `json:"relay_offers,omitempty"`
	ID          string   `json:"id"`
	Provider    string   `json:"provider"`
	State       string   `json:"state"`
}

type attentionJob struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type attentionReport struct {
	SharedRelayStatusFile string                      `json:"shared_relay_status_file,omitempty"`
	LatestTermux          *relayReference             `json:"latest_termux_to_pc,omitempty"`
	Version               int                         `json:"version"`
	SampledAt             time.Time                   `json:"sampled_at"`
	SnapshotSource        string                      `json:"snapshot_source"`
	Host                  string                      `json:"host"`
	HostCheckedAt         time.Time                   `json:"host_checked_at,omitempty"`
	HostSource            string                      `json:"host_source"`
	HostChecks            map[string]systemCheckProbe `json:"host_checks"`
	HourlyHost            string                      `json:"hourly_host,omitempty"`
	HourlyCheckedAt       time.Time                   `json:"hourly_checked_at,omitempty"`
	HourlyChecks          map[string]systemCheckProbe `json:"hourly_checks,omitempty"`
	Agents                []attentionAgent            `json:"agents"`
	Jobs                  []attentionJob              `json:"jobs"`
	OmittedAgents         int                         `json:"omitted_agents,omitempty"`
	OmittedJobs           int                         `json:"omitted_jobs,omitempty"`
	OmittedIncidents      int                         `json:"omitted_incidents,omitempty"`
	Incidents             []attentionIncident         `json:"incidents"`
	Diagnostics           []attentionDiag             `json:"diagnostics,omitempty"`
}

type attentionDiag struct {
	JobID       string `json:"job_id"`
	ResultBytes int    `json:"result_bytes"`
	StderrBytes int    `json:"stderr_bytes"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	HaltKind    string `json:"halt_kind,omitempty"`
	HaltCode    string `json:"halt_code,omitempty"`
	Outcome     string `json:"outcome"`
}

type attentionProbeState struct {
	Key    string
	Record systemCheckRecord
}

type attentionDeps struct {
	Now        func() time.Time
	Latest     func() (Snapshot, error)
	Fresh      func() (Snapshot, error)
	Host       func(context.Context) systemCheckRecord
	HostLatest func() (systemCheckRecord, error)
	ProbeState *attentionProbeState
	Diagnose   func(Job) attentionDiag
}

func defaultAttentionDeps() attentionDeps {
	return attentionDeps{
		Now:    time.Now,
		Latest: func() (Snapshot, error) { return readLatest(10 * time.Second) },
		Fresh:  collectSnapshot,
		Host: func(ctx context.Context) systemCheckRecord {
			return systemCheckCollect(ctx, systemCheckDefaultSources())
		},
		HostLatest: func() (systemCheckRecord, error) {
			path, err := systemCheckPath()
			if err != nil {
				return systemCheckRecord{}, err
			}
			return systemCheckLatest(path)
		},
		Diagnose: diagnoseAttentionJob,
	}
}

func attentionSafeID(id string) bool { return carlPerfSessionID.MatchString(id) }

func readAttentionTail(path string, limit int64) []byte {
	if path == "" {
		return nil
	}
	pre, err := os.Lstat(path)
	if err != nil || !pre.Mode().IsRegular() {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if info.Size() > limit {
		_, _ = f.Seek(-limit, io.SeekEnd)
	}
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return b
}

func diagnoseAttentionJob(j Job) attentionDiag {
	d := attentionDiag{JobID: j.ID, ExitCode: j.ExitCode, Outcome: "unknown"}
	if j.Halt != nil {
		d.HaltKind = attentionSafeHalt(j.Halt.Kind)
		d.HaltCode = attentionSafeHalt(j.Halt.Code)
	}
	switch j.Status {
	case "failed", "lost", "halted", "queued", "starting":
		d.Outcome = j.Status
	}
	if !attentionSafeID(j.ID) {
		return d
	}
	dir, err := jobDir(j.ID)
	if err != nil {
		return d
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return d
	}
	// Use the bridge's fixed job layout, never paths supplied by a job record.
	result := readAttentionTail(filepath.Join(dir, "result.txt"), 4096)
	stderr := readAttentionTail(filepath.Join(dir, "stderr.log"), 4096)
	d.ResultBytes, d.StderrBytes = len(result), len(stderr)
	if d.Outcome == "unknown" && len(result) > 0 {
		d.Outcome = "result_present"
	}
	return d
}

func attentionSafeHalt(s string) string {
	switch s {
	case "usage_limit", "rate_limit", "context_limit", "time_limit", "usage_limit_exceeded", "rate_limit_exceeded", "context_length_exceeded":
		return s
	}
	return "unknown"
}

func attentionSafeProbe(p systemCheckProbe) systemCheckProbe {
	switch p.Status {
	case "ok", "degraded", "unavailable":
	default:
		p.Status = "unknown"
	}
	switch p.Reason {
	case "", "state_unavailable", "snapshot_unavailable", "snapshot_invalid", "snapshot_in_future", "snapshot_stale", "endpoint_invalid", "http_unavailable", "http_status", "nvidia_smi_missing", "nvidia_probe_failed", "nvidia_output_invalid", "vram_low", "meminfo_unavailable", "meminfo_invalid", "memory_low", "home_unavailable", "filesystem_unavailable", "disk_low", "log_write_failed":
	default:
		p.Reason = "unknown"
	}
	return p
}

func attentionSafeChecks(h systemCheckRecord) map[string]systemCheckProbe {
	return map[string]systemCheckProbe{"monitor": attentionSafeProbe(h.Monitor), "ollama": attentionSafeProbe(h.Ollama), "gpu": attentionSafeProbe(h.GPU), "memory": attentionSafeProbe(h.Memory), "home_disk": attentionSafeProbe(h.HomeDisk)}
}

func attentionHostState(h systemCheckRecord) string {
	if h.Result == "degraded" {
		return "degraded"
	}
	if h.Result == "ok" {
		return "ok"
	}
	return "unknown"
}

func collectCarlAttention(ctx context.Context, d attentionDeps) (attentionReport, error) {
	now := d.Now().UTC()
	r := attentionReport{Version: 1, SampledAt: now, SnapshotSource: "latest", Agents: []attentionAgent{}, Jobs: []attentionJob{}, Incidents: []attentionIncident{}}
	r.LatestTermux, r.SharedRelayStatusFile = relayAttentionReferences()
	s, err := d.Latest()
	if err != nil {
		r.SnapshotSource = "direct_refresh"
		s, err = d.Fresh()
		if err != nil {
			r.SnapshotSource = "unavailable"
			r.Incidents = append(r.Incidents, attentionIncident{Key: "monitor", Kind: "monitor_unavailable", State: "open", Action: "escalate"})
		}
		if r.SnapshotSource == "direct_refresh" {
			r.Incidents = append(r.Incidents, attentionIncident{Key: "monitor", Kind: "monitor_stale", State: "open", Action: "direct_refresh_completed"})
		}
	}
	if err == nil {
		for _, a := range s.Agents {
			if !attentionSafeID(a.ID) || a.ActivityState == "loaded" || a.Provider == "local" {
				continue
			}
			state := a.ActivityState
			if !a.SampledAt.IsZero() && now.Sub(a.SampledAt) > 2*time.Minute && a.HostPID <= 0 {
				state = "stale"
			}
			switch state {
			case "active", "approval_required", "awaiting_confirmation", "halted_usage", "error", "running_job", "has_running_children", "ready", "idle", "unverified", "tool_use", "thinking", "cancelled", "stale":
			default:
				state = "unverified"
			}
			provider := a.Provider
			switch provider {
			case "claude", "codex", "carl":
			default:
				provider = "unknown"
			}
			var offers []string
			for _, id := range a.RelayOffers {
				if relayTicketPattern.MatchString(id) && len(offers) < 8 {
					offers = append(offers, id)
				}
			}
			r.Agents = append(r.Agents, attentionAgent{ID: a.ID, Provider: provider, State: state, RelayOffers: offers})
			kind, action := "", ""
			switch state {
			case "approval_required", "awaiting_confirmation":
				kind, action = "approval_required", "notify_owner"
			case "halted_usage":
				kind, action = "agent_halted", "inspect_job"
			case "error":
				kind, action = "agent_error", "inspect_job"
			case "stale":
				if a.ActivityState == "approval_required" || a.ActivityState == "halted_usage" || a.ActivityState == "error" {
					kind, action = "agent_data_stale", "refresh_before_triage"
				}
			}
			if kind != "" {
				r.Incidents = append(r.Incidents, attentionIncident{Key: "agent:" + a.ID, Kind: kind, State: "open", Action: action, AgentID: a.ID})
			}
		}
		for _, j := range s.Jobs {
			if !attentionSafeID(j.ID) {
				continue
			}
			status := j.Status
			switch status {
			case "queued", "starting", "running", "completed", "failed", "lost", "halted", "stopped":
			default:
				status = "unknown"
			}
			r.Jobs = append(r.Jobs, attentionJob{ID: j.ID, Status: status})
			kind, action := "", ""
			switch status {
			case "halted":
				if j.AcknowledgedAt == nil {
					kind, action = "job_halted", "inspect_and_escalate"
				}
			case "failed", "lost":
				kind, action = "job_"+j.Status, "inspect_and_escalate"
			case "queued", "starting":
				if !j.CreatedAt.IsZero() && now.Sub(j.CreatedAt) > 24*time.Hour && !alive(j.WorkerPID, j.WorkerStart) {
					kind, action = "job_stuck", "inspect_launcher"
				}
			}
			if kind != "" {
				r.Incidents = append(r.Incidents, attentionIncident{Key: "job:" + j.ID, Kind: kind, State: "open", Action: action, JobID: j.ID})
				if len(r.Diagnostics) < 5 {
					r.Diagnostics = append(r.Diagnostics, d.Diagnose(j))
				}
			}
		}
	}
	var host systemCheckRecord
	if d.HostLatest != nil {
		host, err = d.HostLatest()
	} else {
		err = errors.New("hourly unavailable")
	}
	if err == nil {
		r.HostSource = "hourly"
		r.HostCheckedAt = host.Time
		r.HourlyHost, r.HourlyCheckedAt, r.HourlyChecks = attentionHostState(host), host.Time, attentionSafeChecks(host)
	} else {
		r.HostSource = "hourly_unavailable"
	}
	stale := err != nil || host.Time.IsZero() || now.Sub(host.Time) > 90*time.Minute || host.Time.After(now.Add(5*time.Second))
	if stale || attentionHostState(host) == "degraded" {
		key := r.HostSource + ":" + host.Time.Format(time.RFC3339) + ":" + strconv.FormatInt(now.Unix()/3600, 10)
		if d.ProbeState != nil && d.ProbeState.Key == key {
			host = d.ProbeState.Record
			r.HostSource = "transition_probe_cached"
		} else {
			host = d.Host(ctx)
			if d.ProbeState != nil {
				d.ProbeState.Key, d.ProbeState.Record = key, host
			}
			r.HostSource = "transition_probe"
		}
		r.HostCheckedAt = host.Time
		if stale {
			r.Incidents = append(r.Incidents, attentionIncident{Key: "hourly", Kind: "hourly_stale", State: "open", Action: "check_hourly_schedule"})
		}
	}
	r.Host = attentionHostState(host)
	if r.Host == "degraded" {
		r.Incidents = append(r.Incidents, attentionIncident{Key: "host", Kind: "host_degraded", State: "open", Action: "inspect_host_checks"})
	}
	r.HostChecks = attentionSafeChecks(host)
	sort.Slice(r.Agents, func(i, j int) bool { return r.Agents[i].ID < r.Agents[j].ID })
	sort.Slice(r.Jobs, func(i, j int) bool { return r.Jobs[i].ID < r.Jobs[j].ID })
	sort.Slice(r.Incidents, func(i, j int) bool { return r.Incidents[i].Key < r.Incidents[j].Key })
	if len(r.Agents) > 32 {
		r.OmittedAgents, r.Agents = len(r.Agents)-32, r.Agents[:32]
	}
	if len(r.Jobs) > 32 {
		r.OmittedJobs, r.Jobs = len(r.Jobs)-32, r.Jobs[:32]
	}
	if len(r.Incidents) > 64 {
		r.OmittedIncidents, r.Incidents = len(r.Incidents)-64, r.Incidents[:64]
	}
	return r, nil
}

func carlAttentionCommand(args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: carl attention")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r, err := collectCarlAttention(ctx, defaultAttentionDeps())
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(r)
}

type attentionTransition struct {
	Time       time.Time      `json:"time"`
	Session    string         `json:"session"`
	Key        string         `json:"key"`
	Kind       string         `json:"kind"`
	State      string         `json:"state"`
	Diagnostic *attentionDiag `json:"diagnostic,omitempty"`
}

func (s *harnessSession) attentionChanges(r attentionReport) []attentionIncident {
	if s.AttentionSeen == nil {
		s.AttentionSeen = map[string]string{}
	}
	next := map[string]string{}
	changed := []attentionIncident{}
	for _, incident := range r.Incidents {
		next[incident.Key] = incident.Kind
		if s.AttentionSeen[incident.Key] != incident.Kind {
			changed = append(changed, incident)
			transition := attentionTransition{Time: r.SampledAt, Session: s.diagnosticSessionID(), Key: incident.Key, Kind: incident.Kind, State: "open"}
			for i := range r.Diagnostics {
				if r.Diagnostics[i].JobID == incident.JobID && incident.JobID != "" {
					transition.Diagnostic = &r.Diagnostics[i]
					break
				}
			}
			s.logAttention(transition)
		}
	}
	for key, kind := range s.AttentionSeen {
		if _, ok := next[key]; !ok {
			if r.SnapshotSource == "unavailable" && key != "monitor" {
				next[key] = kind
				continue
			}
			s.logAttention(attentionTransition{Time: r.SampledAt, Session: s.diagnosticSessionID(), Key: key, Kind: kind, State: "resolved"})
		}
	}
	s.AttentionSeen = next
	return changed
}

func (s *harnessSession) logAttention(t attentionTransition) {
	path, err := harnessLogPath("attention.jsonl")
	if err != nil {
		fmt.Fprintln(s.warningWriter(), "Carl: attention log unavailable:", err)
		return
	}
	b, _ := json.Marshal(t)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		fmt.Fprintln(s.warningWriter(), "Carl: attention log unavailable:", err)
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		fmt.Fprintln(s.warningWriter(), "Carl: attention log unavailable:", err)
		return
	}
	_, err = f.Write(append(b, '\n'))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		fmt.Fprintln(s.warningWriter(), "Carl: attention log unavailable:", err)
	}
}
