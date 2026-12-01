package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

type bridgeInspection struct {
	path    string
	args    []string
	grep    string
	logPath string
	home    string
}

var (
	bridgeUnit  = regexp.MustCompile(`^agent-bridge(?:-[A-Za-z0-9_.@-]+)?(?:\.(?:service|timer|socket|path))?$`)
	bridgeJobID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}-[0-9]+$`)
)

// inspectionWords accepts shell quoting for arguments, but no shell expansion or
// operators other than the one pipe handled by parseInspectionWithHome.
func inspectionWords(command string) ([]string, bool) {
	var words []string
	var word strings.Builder
	quote := byte(0)
	active := false
	flush := func() {
		if active {
			words = append(words, word.String())
			word.Reset()
			active = false
		}
	}
	for i := 0; i < len(command); i++ {
		c := command[i]
		if c == '\n' || c == '\r' || c == '\\' || c == '`' || c == ';' || c == '&' || c == '<' || c == '>' || c == '(' || c == ')' || c == '{' || c == '}' {
			return nil, false
		}
		if c == '$' && !strings.HasPrefix(command[i:], "$HOME") {
			return nil, false
		}
		if quote == 0 {
			switch c {
			case ' ', '\t':
				flush()
				continue
			case '\'', '"':
				quote, active = c, true
				continue
			case '|':
				flush()
				words = append(words, "|")
				continue
			}
		} else if c == quote {
			quote = 0
			continue
		}
		active = true
		word.WriteByte(c)
	}
	if quote != 0 {
		return nil, false
	}
	flush()
	return words, len(words) > 0
}

func inspectionLines(raw string) bool {
	n, err := strconv.Atoi(raw)
	return err == nil && n >= 1 && n <= 200 && strconv.Itoa(n) == raw
}

func inspectionUtility(word, name string) bool {
	return word == name || word == "/usr/bin/"+name
}

func parseInspection(command string) (bridgeInspection, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return bridgeInspection{}, false
	}
	return parseInspectionWithHome(command, home)
}

func parseInspectionWithHome(command, home string) (bridgeInspection, bool) {
	w, ok := inspectionWords(command)
	if !ok {
		return bridgeInspection{}, false
	}
	deny := func() (bridgeInspection, bool) { return bridgeInspection{}, false }
	if inspectionUtility(w[0], "systemctl") {
		w = w[1:]
		args := []string{}
		if len(w) > 0 && w[0] == "--user" {
			args, w = append(args, "--user"), w[1:]
		}
		if len(w) == 2 && w[0] == "status" && (bridgeUnit.MatchString(w[1]) || w[1] == "agent-bridge*") {
			return bridgeInspection{path: "/usr/bin/systemctl", args: append(args, "--no-pager", "--plain", "status", w[1])}, true
		}
		if len(w) == 5 && w[0] == "list-units" && (w[1] == "--all" || w[1] == "--type=service") && w[2] == "|" && inspectionUtility(w[3], "grep") && (w[4] == "agent-bridge" || bridgeJobID.MatchString(w[4])) {
			return bridgeInspection{path: "/usr/bin/systemctl", args: append(args, "--no-pager", "--plain", "list-units", w[1]), grep: w[4]}, true
		}
		return deny()
	}
	if inspectionUtility(w[0], "journalctl") {
		w = w[1:]
		args := []string{}
		if len(w) > 0 && w[0] == "--user" {
			args, w = append(args, "--user"), w[1:]
		}
		if len(w) == 4 && w[0] == "-u" && (bridgeUnit.MatchString(w[1]) || w[1] == "agent-bridge*") && w[2] == "-n" && inspectionLines(w[3]) {
			return bridgeInspection{path: "/usr/bin/journalctl", args: append(args, "--no-pager", "--no-hostname", "-u", w[1], "-n", w[3])}, true
		}
		return deny()
	}
	if len(w) == 4 && inspectionUtility(w[0], "tail") && w[1] == "-n" && inspectionLines(w[2]) {
		if path, ok := inspectionJobPath(w[3], home, true); ok {
			return bridgeInspection{path: "/usr/bin/tail", args: []string{"-n", w[2]}, logPath: path, home: home}, true
		}
	}
	if len(w) == 3 && inspectionUtility(w[0], "ls") && w[1] == "-ld" {
		if path, ok := inspectionJobPath(w[2], home, false); ok {
			return bridgeInspection{path: "/usr/bin/ls", args: []string{"-ld", "--", path}}, true
		}
	}
	return deny()
}

func inspectionJobPath(raw, home string, events bool) (string, bool) {
	if strings.HasPrefix(raw, "$HOME/") {
		raw = filepath.Join(home, strings.TrimPrefix(raw, "$HOME/"))
	} else if strings.HasPrefix(raw, "~/") {
		raw = filepath.Join(home, strings.TrimPrefix(raw, "~/"))
	}
	root := filepath.Join(home, ".local", "state", "agent-bridge", "jobs")
	if !strings.HasPrefix(raw, root+string(os.PathSeparator)) || filepath.Clean(raw) != strings.TrimSuffix(raw, "/") {
		return "", false
	}
	rel := strings.TrimSuffix(strings.TrimPrefix(raw, root+string(os.PathSeparator)), "/")
	parts := strings.Split(rel, string(os.PathSeparator))
	if events && strings.HasSuffix(raw, "/") || len(parts) != 1 && !(events && len(parts) == 2 && parts[1] == "events.jsonl") {
		return "", false
	}
	if !bridgeJobID.MatchString(parts[0]) || events && len(parts) != 2 {
		return "", false
	}
	job := filepath.Join(root, parts[0])
	info, err := os.Lstat(job)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	resolvedJob, err := filepath.EvalSymlinks(job)
	if err != nil || resolvedJob != filepath.Join(resolvedRoot, parts[0]) {
		return "", false
	}
	if events {
		file, err := openInspectionLog(raw, home)
		if err != nil {
			return "", false
		}
		file.Close()
	}
	return raw, true
}

func openInspectionLog(path, home string) (*os.File, error) {
	root := filepath.Join(home, ".local", "state", "agent-bridge", "jobs")
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	rootFD, err := syscall.Open(resolved, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(rootFD)
	job := filepath.Base(filepath.Dir(path))
	jobFD, err := syscall.Openat(rootFD, job, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(jobFD)
	fd, err := syscall.Openat(jobFD, "events.jsonl", syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("events file is not regular")
	}
	return file, nil
}

func runInspection(ctx context.Context, cwd string, command bridgeInspection) string {
	commandCtx, cancel := context.WithTimeout(ctx, harnessToolLimit)
	defer cancel()
	cmd := exec.CommandContext(commandCtx, command.path, command.args...)
	cmd.Dir = cwd
	if command.logPath != "" {
		file, err := openInspectionLog(command.logPath, command.home)
		if err != nil {
			return "error: " + err.Error() + "\n"
		}
		defer file.Close()
		cmd.Stdin = file
	}
	cmd.Env = append(os.Environ(), "SYSTEMD_PAGER=cat", "SYSTEMD_COLORS=0", "PAGER=cat")
	var output cappedWriter
	output.Limit = 16 << 10
	if command.grep == "" {
		cmd.Stdout, cmd.Stderr = &output, &output
		err := cmd.Run()
		if commandCtx.Err() != nil {
			return "error: " + commandCtx.Err().Error() + "\n" + output.String()
		}
		if err != nil {
			return "error: " + err.Error() + "\n" + output.String()
		}
		return output.String()
	}
	var listing cappedWriter
	listing.Limit = 1 << 20
	cmd.Stdout, cmd.Stderr = &listing, &output
	if err := cmd.Run(); err != nil {
		if commandCtx.Err() != nil {
			return "error: " + commandCtx.Err().Error() + "\n" + output.String()
		}
		return "error: " + err.Error() + "\n" + output.String()
	}
	if listing.Len() >= listing.Limit {
		return "error: inspection output exceeded limit\n" + output.String()
	}
	grep := exec.CommandContext(commandCtx, "/usr/bin/grep", "-F", "--", command.grep)
	grep.Dir = cwd
	grep.Stdin = strings.NewReader(listing.String())
	grep.Stdout, grep.Stderr = &output, &output
	err := grep.Run()
	if commandCtx.Err() != nil {
		return "error: " + commandCtx.Err().Error() + "\n" + output.String()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "error: exit status 1\n" + output.String()
		}
		return "error: " + err.Error() + "\n" + output.String()
	}
	return output.String()
}
