package main

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed packaging/profiles.yaml
var defaultProfiles embed.FS

type Profile struct {
	Name                                     string
	Agent                                    string
	Model                                    string
	Effort                                   string
	TimeLimit                                time.Duration
	MaxOwnedPaths                            int
	MaxAvoidPaths                            int
	MaxDetailBytes                           int
	MaxFiles                                 int
	MaxLines                                 int
	MaxChecks                                int
	MinOwnedPaths                            int
	MinDetailBytes                           int
	MinFiles                                 int
	MinLines                                 int
	MinChecks                                int
	MinSubsystems                            int
	NumCtx, NumThread, NumPredict, MaxRounds int
	Think                                    *bool
	KeepAlive                                time.Duration
	Tools                                    string
}

var profileOrder = []string{"ollama-quick", "codex-quick", "claude-quick", "ollama-std", "codex-std", "claude-std", "ollama-epm", "codex-deep", "claude-epm", "claude-deep"}

// Ollama remains the transport and a legacy spelling for Carl in profiles and requests.
func canonicalAgent(agent string) string {
	if agent == "ollama" {
		return "carl"
	}
	return agent
}

func parseProfiles(data []byte) (map[string]Profile, error) {
	profiles := map[string]Profile{}
	name := ""
	seen := map[string]bool{}
	fields := map[string]bool{}
	header := false
	for n, raw := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(raw) == "" || strings.HasPrefix(strings.TrimSpace(raw), "#") {
			continue
		}
		if raw == "profiles:" {
			if header || len(profiles) != 0 {
				return nil, errors.New("duplicate profiles header")
			}
			header = true
			continue
		}
		if !header {
			return nil, errors.New("missing profiles header")
		}
		if strings.HasPrefix(raw, "  ") && !strings.HasPrefix(raw, "    ") && strings.HasSuffix(raw, ":") {
			name = strings.TrimSuffix(strings.TrimSpace(raw), ":")
			if !taskName.MatchString(name) || seen[name] {
				return nil, fmt.Errorf("invalid or duplicate profile on line %d", n+1)
			}
			seen[name] = true
			profiles[name] = Profile{Name: name}
			continue
		}
		if !strings.HasPrefix(raw, "    ") || strings.HasPrefix(raw, "     ") || name == "" {
			return nil, fmt.Errorf("invalid profile indentation on line %d", n+1)
		}
		key, value, ok := strings.Cut(strings.TrimSpace(raw), ":")
		if !ok || strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("invalid profile field on line %d", n+1)
		}
		value = strings.TrimSpace(value)
		p := profiles[name]
		if fields[name+"/"+key] {
			return nil, fmt.Errorf("duplicate %s", key)
		}
		fields[name+"/"+key] = true
		switch key {
		case "agent":
			if p.Agent != "" {
				return nil, errors.New("duplicate agent")
			}
			p.Agent = value
		case "model":
			if p.Model != "" {
				return nil, errors.New("duplicate model")
			}
			p.Model = value
		case "effort":
			if p.Effort != "" {
				return nil, errors.New("duplicate effort")
			}
			p.Effort = value
		case "time_limit":
			if p.TimeLimit != 0 {
				return nil, errors.New("duplicate time_limit")
			}
			var err error
			p.TimeLimit, err = time.ParseDuration(value)
			if err != nil {
				return nil, err
			}
		case "max_owned_paths", "max_avoid_paths", "max_detail_bytes", "max_files", "max_lines", "max_checks", "min_owned_paths", "min_detail_bytes", "min_files", "min_lines", "min_checks", "min_subsystems":
			limit, err := strconv.Atoi(value)
			if err != nil || limit <= 0 {
				return nil, fmt.Errorf("invalid %s on line %d", key, n+1)
			}
			switch key {
			case "max_owned_paths":
				p.MaxOwnedPaths = limit
			case "max_avoid_paths":
				p.MaxAvoidPaths = limit
			case "max_detail_bytes":
				p.MaxDetailBytes = limit
			case "max_files":
				p.MaxFiles = limit
			case "max_lines":
				p.MaxLines = limit
			case "max_checks":
				p.MaxChecks = limit
			case "min_owned_paths":
				p.MinOwnedPaths = limit
			case "min_detail_bytes":
				p.MinDetailBytes = limit
			case "min_files":
				p.MinFiles = limit
			case "min_lines":
				p.MinLines = limit
			case "min_checks":
				p.MinChecks = limit
			case "min_subsystems":
				p.MinSubsystems = limit
			}
		case "num_ctx", "num_thread", "num_predict", "max_rounds":
			n, err := strconv.Atoi(value)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("invalid %s", key)
			}
			switch key {
			case "num_ctx":
				p.NumCtx = n
			case "num_thread":
				p.NumThread = n
			case "num_predict":
				p.NumPredict = n
			case "max_rounds":
				p.MaxRounds = n
			}
		case "think":
			b, err := strconv.ParseBool(value)
			if err != nil || value != "true" && value != "false" {
				return nil, errors.New("invalid think")
			}
			p.Think = &b
		case "keep_alive":
			var err error
			p.KeepAlive, err = time.ParseDuration(value)
			if err != nil || p.KeepAlive <= 0 {
				return nil, errors.New("invalid keep_alive")
			}
		case "tools":
			if value != "full" && value != "read" {
				return nil, errors.New("invalid tools")
			}
			p.Tools = value
		default:
			return nil, fmt.Errorf("unknown profile field %q", key)
		}
		profiles[name] = p
	}
	if len(profiles) == 0 {
		return nil, errors.New("no profiles")
	}
	for name, p := range profiles {
		if p.Agent != "claude" && p.Agent != "codex" && canonicalAgent(p.Agent) != "carl" || p.Model == "" || strings.ContainsAny(p.Model, " \t\n") || p.TimeLimit <= 0 || p.Effort != "low" && p.Effort != "medium" && p.Effort != "high" || canonicalAgent(p.Agent) != "carl" && (p.NumCtx != 0 || p.NumThread != 0 || p.NumPredict != 0 || p.MaxRounds != 0 || p.Think != nil || p.KeepAlive != 0 || p.Tools != "") {
			return nil, fmt.Errorf("invalid profile %q", name)
		}
	}
	return profiles, nil
}

func loadProfiles() (map[string]Profile, error) {
	if override := os.Getenv("AGENT_BRIDGE_PROFILES"); override != "" {
		b, err := os.ReadFile(override)
		if err != nil {
			return nil, err
		}
		return parseProfiles(b)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, ".config", "agent-bridge", "profiles.yaml")
	if b, err := os.ReadFile(path); err == nil {
		return parseProfiles(b)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	b, err := defaultProfiles.ReadFile("packaging/profiles.yaml")
	if err != nil {
		return nil, err
	}
	return parseProfiles(b)
}

func profileRank(name string) int {
	if name == "ollama-phone" {
		return 0
	}
	for i, candidate := range profileOrder {
		if name == candidate {
			return i
		}
	}
	return -1
}
func defaultProfile(agent, role string) string {
	if canonicalAgent(agent) == "carl" {
		if role == "epm" {
			return "ollama-epm"
		}
		return "ollama-std"
	}
	if role == "epm" {
		return "claude-epm"
	}
	if agent == "claude" {
		return "claude-std"
	}
	return "codex-std"
}
func profileAllowed(name string, fromJob, userOverride bool) bool {
	if userOverride {
		return true
	}
	if name == "claude-deep" {
		return false
	}
	if fromJob && name == "claude-epm" {
		return true
	}
	return true
}

type ProfileSelection struct {
	Source      string   `json:"source"`
	Reason      string   `json:"reason"`
	Complexity  string   `json:"complexity,omitempty"`
	OwnedPaths  int      `json:"owned_paths"`
	AvoidPaths  int      `json:"avoid_paths"`
	Checks      int      `json:"checks"`
	DetailBytes int64    `json:"detail_bytes"`
	Files       int      `json:"files"`
	Lines       int      `json:"lines"`
	Subsystems  int      `json:"subsystems"`
	Missing     []string `json:"missing,omitempty"`
}

type taskSignals struct {
	Owns        []string
	Avoid       []string
	Checks      []string
	Goal        string
	Detail      string
	Complexity  string
	DetailBytes int64
	Files       int
	Lines       int
	Subsystems  int
	Missing     []string
}

// parseTaskSignals reads only fields in a task v1 envelope. Detail prose and
// other prompt text cannot raise the tier.
func parseTaskSignals(prompt []byte) taskSignals {
	var s taskSignals
	lines := strings.Split(string(prompt), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "task: v1" {
		s.Missing = append(s.Missing, "task envelope")
		return s
	}
	listKey := ""
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			listKey = ""
			key, value, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			value = strings.TrimSpace(value)
			switch key {
			case "goal":
				s.Goal = value
			case "detail":
				s.Detail = strings.Trim(value, "'\"")
			case "complexity":
				s.Complexity = value
			case "owns", "avoid", "checks":
				listKey = key
				if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
					for _, p := range strings.Split(value[1:len(value)-1], ",") {
						if p = strings.Trim(strings.TrimSpace(p), "'\""); p != "" {
							switch key {
							case "owns":
								s.Owns = append(s.Owns, p)
							case "avoid":
								s.Avoid = append(s.Avoid, p)
							case "checks":
								s.Checks = append(s.Checks, p)
							}
						}
					}
					listKey = ""
				}
			}
		} else if listKey != "" && strings.HasPrefix(strings.TrimSpace(line), "- ") {
			p := strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")), "'\"")
			switch listKey {
			case "owns":
				s.Owns = append(s.Owns, p)
			case "avoid":
				s.Avoid = append(s.Avoid, p)
			case "checks":
				s.Checks = append(s.Checks, p)
			}
		}
	}
	if len(s.Owns) == 0 {
		s.Missing = append(s.Missing, "owns")
	}
	if len(s.Checks) == 0 {
		s.Missing = append(s.Missing, "checks")
	}
	if s.Detail == "" {
		s.Missing = append(s.Missing, "detail")
	}
	return s
}

func measureTask(prompt []byte, cwd string) taskSignals {
	s := parseTaskSignals(prompt)
	if s.Detail != "" {
		if !filepath.IsAbs(s.Detail) {
			s.Missing = append(s.Missing, "absolute detail path")
		} else if st, err := os.Stat(s.Detail); err != nil || !st.Mode().IsRegular() {
			s.Missing = append(s.Missing, "detail file")
		} else {
			s.DetailBytes = st.Size()
		}
	}
	segments := map[string]bool{}
	for _, own := range s.Owns {
		clean := filepath.Clean(own)
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
			s.Missing = append(s.Missing, "safe owned path")
			continue
		}
		path := filepath.Join(cwd, clean)
		st, err := os.Lstat(path)
		if err != nil {
			s.Missing = append(s.Missing, "owned path: "+own)
			continue
		}
		segment := "."
		if st.IsDir() {
			segment = strings.Split(filepath.ToSlash(clean), "/")[0]
		} else if strings.Contains(filepath.ToSlash(clean), "/") {
			segment = strings.Split(filepath.ToSlash(clean), "/")[0]
		}
		segments[segment] = true
		if st.Mode().IsRegular() {
			n, err := countLines(path)
			if err != nil {
				s.Missing = append(s.Missing, "read: "+own)
			} else {
				s.Files++
				s.Lines += n
			}
			continue
		}
		if !st.IsDir() {
			s.Missing = append(s.Missing, "regular owned path: "+own)
			continue
		}
		err = filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			n, e := countLines(p)
			if e != nil {
				return e
			}
			s.Files++
			s.Lines += n
			return nil
		})
		if err != nil {
			s.Missing = append(s.Missing, "walk: "+own)
		}
	}
	s.Subsystems = len(segments)
	return s
}

func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	buf := make([]byte, 32*1024)
	lines, size, last := 0, 0, byte(0)
	for {
		n, err := f.Read(buf)
		for _, c := range buf[:n] {
			if c == '\n' {
				lines++
			}
		}
		if n > 0 {
			size += n
			last = buf[n-1]
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if size > 0 && last != '\n' {
		lines++
	}
	return lines, nil
}

var hardTask = regexp.MustCompile(`(?i)\b(deadlock|race condition|concurren\w*|sandbox|security|hard bug)\b`)

func scoreTask(s taskSignals, quick, deep Profile) (string, ProfileSelection) {
	if quick.MaxOwnedPaths == 0 {
		quick.MaxOwnedPaths = 2
	}
	if quick.MaxAvoidPaths == 0 {
		quick.MaxAvoidPaths = 2
	}
	if quick.MaxDetailBytes == 0 {
		quick.MaxDetailBytes = 2048
	}
	if quick.MaxFiles == 0 {
		quick.MaxFiles = 8
	}
	if quick.MaxLines == 0 {
		quick.MaxLines = 1200
	}
	if quick.MaxChecks == 0 {
		quick.MaxChecks = 2
	}
	if deep.MinOwnedPaths == 0 {
		deep.MinOwnedPaths = 5
	}
	if deep.MinDetailBytes == 0 {
		deep.MinDetailBytes = 8000
	}
	if deep.MinFiles == 0 {
		deep.MinFiles = 40
	}
	if deep.MinLines == 0 {
		deep.MinLines = 10000
	}
	if deep.MinChecks == 0 {
		deep.MinChecks = 5
	}
	if deep.MinSubsystems == 0 {
		deep.MinSubsystems = 3
	}
	d := ProfileSelection{Source: "score", OwnedPaths: len(s.Owns), AvoidPaths: len(s.Avoid), Checks: len(s.Checks), DetailBytes: s.DetailBytes, Files: s.Files, Lines: s.Lines, Subsystems: s.Subsystems, Missing: s.Missing, Complexity: s.Complexity}
	if s.Complexity == "quick" || s.Complexity == "std" || s.Complexity == "deep" {
		d.Source = "stated"
		d.Reason = "requester stated complexity"
		return s.Complexity, d
	}
	if len(s.Missing) != 0 {
		d.Reason = "missing score signals"
		return "std", d
	}
	if hardTask.MatchString(s.Goal) {
		d.Reason = "structured goal names hard work"
		return "deep", d
	}
	if len(s.Owns) >= deep.MinOwnedPaths && s.Subsystems >= deep.MinSubsystems || len(s.Checks) >= deep.MinChecks && s.Subsystems >= 2 || s.DetailBytes >= int64(deep.MinDetailBytes) && s.Files >= deep.MinFiles || s.Files >= deep.MinFiles && s.Lines >= deep.MinLines {
		d.Reason = "large or cross-subsystem task"
		return "deep", d
	}
	if len(s.Owns) <= quick.MaxOwnedPaths && len(s.Avoid) <= quick.MaxAvoidPaths && len(s.Checks) <= quick.MaxChecks && s.Subsystems <= 1 && s.DetailBytes <= int64(quick.MaxDetailBytes) && s.Files <= quick.MaxFiles && s.Lines <= quick.MaxLines {
		d.Reason = "small scoped task"
		return "quick", d
	}
	d.Reason = "mixed or moderate score signals"
	return "std", d
}

func autoProfile(agent, role string, prompt []byte, cwd string, profiles map[string]Profile) (string, ProfileSelection) {
	if role == "epm" || canonicalAgent(agent) == "carl" {
		return defaultProfile(agent, role), ProfileSelection{Source: "default", Reason: "role default"}
	}
	s := measureTask(prompt, cwd)
	tier, d := scoreTask(s, profiles["codex-quick"], profiles["codex-deep"])
	name := agent + "-" + tier
	if _, ok := profiles[name]; !ok || !profileAllowed(name, false, false) {
		d.Reason += "; tier unavailable"
		name = defaultProfile(agent, role)
	}
	return name, d
}
