package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	systemCheckMonitorMaxAge = 30 * time.Second
	systemCheckMemoryMinMiB  = 1024
	systemCheckDiskMinMiB    = 5120
	systemCheckVRAMMinMiB    = 1024
)

type systemCheckProbe struct {
	Status       string  `json:"status"`
	Reason       string  `json:"reason,omitempty"`
	AgeSeconds   *int64  `json:"age_seconds,omitempty"`
	AvailableMiB *uint64 `json:"available_mib,omitempty"`
	FreeMiB      *uint64 `json:"free_mib,omitempty"`
	UsedMiB      *uint64 `json:"used_mib,omitempty"`
	GPUCount     *int    `json:"gpu_count,omitempty"`
}

type systemCheckRecord struct {
	Version  int              `json:"version"`
	Time     time.Time        `json:"time"`
	Result   string           `json:"result"`
	Monitor  systemCheckProbe `json:"monitor"`
	Ollama   systemCheckProbe `json:"ollama"`
	GPU      systemCheckProbe `json:"gpu"`
	Memory   systemCheckProbe `json:"memory"`
	HomeDisk systemCheckProbe `json:"home_disk"`
}

type systemCheckSources struct {
	monitor func(time.Time) systemCheckProbe
	ollama  func(context.Context) systemCheckProbe
	gpu     func(context.Context) systemCheckProbe
	memory  func() systemCheckProbe
	disk    func() systemCheckProbe
	now     func() time.Time
}

func systemCheckDefaultSources() systemCheckSources {
	return systemCheckSources{systemCheckMonitor, systemCheckOllama, systemCheckGPU, systemCheckMemory, systemCheckDisk, time.Now}
}

func systemCheckMonitor(now time.Time) systemCheckProbe {
	path, err := latestPath()
	if err != nil {
		return systemCheckProbe{Status: "degraded", Reason: "state_unavailable"}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return systemCheckProbe{Status: "degraded", Reason: "snapshot_unavailable"}
	}
	var s struct {
		Version   int       `json:"version"`
		SampledAt time.Time `json:"sampled_at"`
	}
	if json.Unmarshal(b, &s) != nil || s.Version != 1 || s.SampledAt.IsZero() {
		return systemCheckProbe{Status: "degraded", Reason: "snapshot_invalid"}
	}
	age := now.Sub(s.SampledAt)
	if age < -5*time.Second {
		return systemCheckProbe{Status: "degraded", Reason: "snapshot_in_future"}
	}
	seconds := int64(age.Seconds())
	if age > systemCheckMonitorMaxAge {
		return systemCheckProbe{Status: "degraded", Reason: "snapshot_stale", AgeSeconds: &seconds}
	}
	return systemCheckProbe{Status: "ok", AgeSeconds: &seconds}
}

func systemCheckOllama(ctx context.Context) systemCheckProbe {
	base := strings.TrimSpace(os.Getenv("OLLAMA_HOST"))
	if base == "" {
		base = "http://127.0.0.1:11434"
	}
	return systemCheckOllamaWithClient(ctx, base, &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
}

func systemCheckOllamaWithClient(ctx context.Context, base string, client *http.Client) systemCheckProbe {
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/tags", nil)
	if err != nil {
		return systemCheckProbe{Status: "degraded", Reason: "endpoint_invalid"}
	}
	resp, err := client.Do(req)
	if err != nil {
		return systemCheckProbe{Status: "degraded", Reason: "http_unavailable"}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return systemCheckProbe{Status: "degraded", Reason: "http_status"}
	}
	return systemCheckProbe{Status: "ok"}
}

func systemCheckGPU(ctx context.Context) systemCheckProbe {
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return systemCheckProbe{Status: "unavailable", Reason: "nvidia_smi_missing"}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	b, err := exec.CommandContext(probeCtx, path, "--query-gpu=memory.used,memory.free", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return systemCheckProbe{Status: "unavailable", Reason: "nvidia_probe_failed"}
	}
	var used, minFree uint64
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		fields := strings.Split(line, ",")
		if len(fields) != 2 {
			return systemCheckProbe{Status: "unavailable", Reason: "nvidia_output_invalid"}
		}
		u, e1 := strconv.ParseUint(strings.TrimSpace(fields[0]), 10, 64)
		f, e2 := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
		if e1 != nil || e2 != nil {
			return systemCheckProbe{Status: "unavailable", Reason: "nvidia_output_invalid"}
		}
		used += u
		if count == 0 || f < minFree {
			minFree = f
		}
		count++
	}
	if count == 0 {
		return systemCheckProbe{Status: "unavailable", Reason: "nvidia_output_invalid"}
	}
	p := systemCheckProbe{Status: "ok", UsedMiB: &used, FreeMiB: &minFree, GPUCount: &count}
	if minFree < systemCheckVRAMMinMiB {
		p.Status = "degraded"
		p.Reason = "vram_low"
	}
	return p
}

func systemCheckMemory() systemCheckProbe {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return systemCheckProbe{Status: "degraded", Reason: "meminfo_unavailable"}
	}
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(line, "MemAvailable:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" {
			break
		}
		kib, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			break
		}
		mib := kib / 1024
		p := systemCheckProbe{Status: "ok", AvailableMiB: &mib}
		if mib < systemCheckMemoryMinMiB {
			p.Status = "degraded"
			p.Reason = "memory_low"
		}
		return p
	}
	return systemCheckProbe{Status: "degraded", Reason: "meminfo_invalid"}
}

func systemCheckDisk() systemCheckProbe {
	home, err := os.UserHomeDir()
	if err != nil {
		return systemCheckProbe{Status: "degraded", Reason: "home_unavailable"}
	}
	var stat syscall.Statfs_t
	if syscall.Statfs(home, &stat) != nil {
		return systemCheckProbe{Status: "degraded", Reason: "filesystem_unavailable"}
	}
	mib := stat.Bavail * uint64(stat.Bsize) / (1024 * 1024)
	p := systemCheckProbe{Status: "ok", FreeMiB: &mib}
	if mib < systemCheckDiskMinMiB {
		p.Status = "degraded"
		p.Reason = "disk_low"
	}
	return p
}

func systemCheckCollect(ctx context.Context, sources systemCheckSources) systemCheckRecord {
	now := sources.now().UTC()
	r := systemCheckRecord{Version: 1, Time: now, Result: "ok", Monitor: sources.monitor(now), Ollama: sources.ollama(ctx), GPU: sources.gpu(ctx), Memory: sources.memory(), HomeDisk: sources.disk()}
	for _, p := range []systemCheckProbe{r.Monitor, r.Ollama, r.GPU, r.Memory, r.HomeDisk} {
		if p.Status == "degraded" {
			r.Result = "degraded"
		}
	}
	return r
}

func systemCheckPath() (string, error) {
	r, err := root()
	if err != nil {
		return "", err
	}
	return filepath.Join(r, "carl", "system-check.jsonl"), nil
}
func systemCheckAppend(path string, r systemCheckRecord) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}
func systemCheckLatest(path string) (systemCheckRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return systemCheckRecord{}, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var last []byte
	for scanner.Scan() {
		if len(scanner.Bytes()) > 0 {
			last = append(last[:0], scanner.Bytes()...)
		}
	}
	if err := scanner.Err(); err != nil {
		return systemCheckRecord{}, err
	}
	if len(last) == 0 {
		return systemCheckRecord{}, errors.New("no system-check records")
	}
	var r systemCheckRecord
	if err := json.Unmarshal(last, &r); err != nil {
		return r, errors.New("latest system-check record invalid")
	}
	if r.Version != 1 || r.Time.IsZero() || (r.Result != "ok" && r.Result != "degraded") {
		return r, errors.New("latest system-check record invalid")
	}
	return r, nil
}
func systemCheckCommand(args []string, out io.Writer) error {
	if len(args) > 1 || (len(args) == 1 && args[0] != "--latest") {
		return errors.New("usage: carl system-check [--latest]")
	}
	path, err := systemCheckPath()
	if err != nil {
		return err
	}
	var r systemCheckRecord
	if len(args) == 1 {
		r, err = systemCheckLatest(path)
		if err != nil {
			return err
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r = systemCheckCollect(ctx, systemCheckDefaultSources())
		if err = systemCheckAppend(path, r); err != nil {
			r.Result = "degraded"
			r.HomeDisk.Status = "degraded"
			r.HomeDisk.Reason = "log_write_failed"
		}
	}
	if e := json.NewEncoder(out).Encode(r); e != nil {
		return e
	}
	if err != nil {
		return fmt.Errorf("system-check log write failed: %w", err)
	}
	if r.Result == "degraded" && len(args) == 0 {
		return errors.New("system-check degraded")
	}
	return nil
}
