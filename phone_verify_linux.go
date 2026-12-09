//go:build linux

package main

import (
	"bytes"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const phoneVerifyStepEnv = "AGENT_BRIDGE_PHONE_VERIFY_STEP"
const phoneRlimitNproc = 6 // Linux RLIMIT_NPROC

// The bound runner is the already-running, trusted executable. It applies limits
// before replacing itself with Go or the generated CLI inside the namespace.
func init() {
	step := os.Getenv(phoneVerifyStepEnv)
	if step == "" {
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "--phone-verify-runner" {
		os.Exit(125)
	}
	limits := []struct {
		resource int
		value    uint64
	}{
		{syscall.RLIMIT_AS, 2 << 30},
		{syscall.RLIMIT_CPU, 40},
		{syscall.RLIMIT_FSIZE, 128 << 20},
		{syscall.RLIMIT_NOFILE, 128},
		{phoneRlimitNproc, 96},
	}
	for _, limit := range limits {
		if syscall.Setrlimit(limit.resource, &syscall.Rlimit{Cur: limit.value, Max: limit.value}) != nil {
			os.Exit(125)
		}
	}
	var argv []string
	switch step {
	case "test":
		argv = []string{"/go/bin/go", "test", "./..."}
	case "vet":
		argv = []string{"/go/bin/go", "vet", "./..."}
	case "build-sample":
		build := exec.Command("/go/bin/go", "build", "-o", "/work/fizzbuzz", ".")
		build.Stdout, build.Stderr = os.Stdout, os.Stderr
		if build.Run() != nil {
			os.Exit(1)
		}
		argv = []string{"/work/fizzbuzz", "15"}
	default:
		os.Exit(125)
	}
	if syscall.Exec(argv[0], argv, os.Environ()) != nil {
		os.Exit(125)
	}
}

const phoneFizzBuzzExpected = "1\n2\nFizz\n4\nBuzz\nFizz\n7\n8\nFizz\nBuzz\n11\nFizz\n13\n14\nFizzBuzz\n"

var phoneVerifyFiles = []string{"go.mod", "main.go", "main_test.go"}

func phoneVerifySnapshot(repo string) ([][]byte, error) {
	if !filepath.IsAbs(repo) || filepath.Clean(repo) != repo {
		return nil, errors.New("verifier repository path must be absolute and clean")
	}
	resolved, err := filepath.EvalSymlinks(repo)
	if err != nil || resolved != repo {
		return nil, errors.New("verifier repository path must have no symlinks")
	}
	fd, err := syscall.Open(repo, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("open verifier repository: %w", err)
	}
	defer syscall.Close(fd)
	files := make([][]byte, 0, len(phoneVerifyFiles))
	total := 0
	for _, name := range phoneVerifyFiles {
		child, err := syscall.Openat(fd, name, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", name, err)
		}
		var st syscall.Stat_t
		err = syscall.Fstat(child, &st)
		if err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Nlink != 1 || st.Size < 0 || st.Size > 64<<10 {
			syscall.Close(child)
			return nil, fmt.Errorf("%s must be a bounded regular single-link file", name)
		}
		f := os.NewFile(uintptr(child), name)
		data, readErr := io.ReadAll(io.LimitReader(f, 64<<10+1))
		f.Close()
		if readErr != nil || len(data) != int(st.Size) || len(data) > 64<<10 {
			return nil, fmt.Errorf("read bounded %s: %v", name, readErr)
		}
		total += len(data)
		if total > 128<<10 {
			return nil, errors.New("verifier sources exceed size limit")
		}
		files = append(files, data)
	}
	return files, nil
}

// verifyPhoneFizzBuzz runs every generated check in a fresh mount, user, PID,
// IPC, UTS and network namespace. The only host inputs are three copied source
// files, the trusted current executable and the Go toolchain.
func verifyPhoneFizzBuzz(repo string) (map[string]string, error) {
	checks := map[string]string{}
	sources, err := phoneVerifySnapshot(repo)
	if err != nil {
		return checks, err
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return checks, fmt.Errorf("verifier isolation unavailable: %w", err)
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		return checks, fmt.Errorf("Go toolchain unavailable: %w", err)
	}
	// A PATH entry may be a symlink (including a user-managed Go installation).
	goBin, err = filepath.EvalSymlinks(goBin)
	if err != nil {
		return checks, fmt.Errorf("resolve Go toolchain: %w", err)
	}
	goRoot := filepath.Dir(filepath.Dir(goBin))
	if _, err = os.Stat(filepath.Join(goRoot, "bin", "go")); err != nil {
		return checks, fmt.Errorf("invalid Go root: %w", err)
	}
	self, err := os.Executable()
	if err != nil {
		return checks, fmt.Errorf("find verifier executable: %w", err)
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return checks, fmt.Errorf("resolve verifier executable: %w", err)
	}
	mounts, err := phoneVerifierMounts(goRoot, self)
	if err != nil {
		return checks, err
	}
	// The output binary and caches persist only in the sandbox's private tmpfs.
	// Each invocation gets a new namespace, so build and sample share one step.
	for _, check := range []struct{ name, step string }{
		{"go test ./...", "test"}, {"go vet ./...", "vet"}, {"go build and fizzbuzz 15", "build-sample"},
	} {
		if err := runPhoneVerifyStep(bwrap, mounts, sources, check.step); err != nil {
			checks[check.name] = "fail"
			return checks, fmt.Errorf("%s: %w", check.name, err)
		}
		checks[check.name] = "pass"
	}
	return checks, nil
}

// Bind the individual Go components so distribution layouts with split, symlinked
// source and headers remain usable without exposing their parent directories.
func phoneVerifierMounts(goRoot, self string) ([]string, error) {
	mounts := []string{"--ro-bind", self, "/runner"}
	for _, name := range []string{"bin", "src", "pkg/tool", "pkg/include", "lib", "VERSION", "go.env"} {
		source, err := filepath.EvalSymlinks(filepath.Join(goRoot, name))
		if err != nil {
			return nil, err
		}
		mounts = append(mounts, "--ro-bind", source, filepath.Join("/go", name))
	}
	executable, err := elf.Open(self)
	if err != nil {
		return nil, err
	}
	defer executable.Close()
	for _, p := range executable.Progs {
		if p.Type != elf.PT_INTERP {
			continue
		}
		// Inspect only our own trusted executable. Never run ldd on generated code.
		cmd := exec.Command("/usr/bin/ldd", self)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("resolve verifier libraries: %w", err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			for _, field := range strings.Fields(line) {
				if filepath.IsAbs(field) {
					mounts = append(mounts, "--ro-bind", field, field)
					break
				}
			}
		}
		break
	}
	return mounts, nil
}

type phoneVerifyOutput struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	cancel context.CancelFunc
	limit  int
}

func (o *phoneVerifyOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.buf.Len()+len(p) > o.limit {
		o.cancel()
		return 0, errors.New("verifier output limit exceeded")
	}
	return o.buf.Write(p)
}

func runPhoneVerifyStep(bwrap string, mounts []string, sources [][]byte, step string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	args := []string{"--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts", "--uid", "65534", "--gid", "65534", "--die-with-parent", "--new-session", "--clearenv", "--proc", "/proc", "--dev", "/dev", "--size", "268435456", "--tmpfs", "/work", "--chmod", "0777", "/work", "--dir", "/work/home", "--chmod", "0777", "/work/home", "--dir", "/work/cache", "--chmod", "0777", "/work/cache", "--dir", "/work/tmp", "--chmod", "0777", "/work/tmp", "--dir", "/src", "--chdir", "/src", "--setenv", "HOME", "/work/home", "--setenv", "GOCACHE", "/work/cache", "--setenv", "GOPATH", "/work", "--setenv", "TMPDIR", "/work/tmp", "--setenv", "GOTOOLCHAIN", "local", "--setenv", "GOPROXY", "off", "--setenv", "GOSUMDB", "off", "--setenv", "GOENV", "off", "--setenv", "GOWORK", "off", "--setenv", "CGO_ENABLED", "0", "--setenv", "PATH", "/go/bin", "--setenv", phoneVerifyStepEnv, step}
	args = append(args, mounts...)
	args = append(args, "--setenv", "GOMAXPROCS", "2", "--setenv", "GOFLAGS", "-p=2")
	var extras []*os.File
	for i, source := range sources {
		f, err := os.CreateTemp("", "phone-verify-source-")
		if err != nil {
			return err
		}
		os.Remove(f.Name())
		defer f.Close()
		if _, err := f.Write(source); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		extras = append(extras, f)
		args = append(args, "--perms", "0444", "--file", fmt.Sprint(3+i), "/src/"+phoneVerifyFiles[i])
	}
	args = append(args, "--remount-ro", "/", "--", "/runner", "--phone-verify-runner")
	cmd := exec.CommandContext(ctx, bwrap, args...)
	cmd.ExtraFiles = extras
	cmd.Stdin = nil
	output := &phoneVerifyOutput{cancel: cancel, limit: 256 << 10}
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	if ctx.Err() != nil {
		return fmt.Errorf("sandbox timeout or output limit: %w", ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("sandbox failed: %w: %s", err, strings.TrimSpace(output.buf.String()))
	}
	if step == "build-sample" && output.buf.String() != phoneFizzBuzzExpected {
		return fmt.Errorf("FizzBuzz CLI output mismatch: %q", output.buf.String())
	}
	return nil
}
