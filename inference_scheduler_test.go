package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func awaitInferenceQueue(t *testing.T, size int) []inferenceWaiter {
	t.Helper()
	state, err := modelStateDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := inferenceQueueDir(state)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		var q []inferenceWaiter
		err := withModelLock(dir, func() error { var e error; q, e = inferenceWaiters(dir, time.Now()); return e })
		if err != nil {
			t.Fatal(err)
		}
		if len(q) == size {
			return q
		}
		time.Sleep(time.Millisecond * 5)
	}
	t.Fatalf("queue never reached %d", size)
	return nil
}

func TestInferencePriorityAndAging(t *testing.T) {
	if inferencePriority("interactive", 0) != 2 || inferencePriority("dispatcher", 0) != 2 || inferencePriority("epm", 0) != 1 || inferencePriority("worker", 0) != 0 || inferencePriority("worker", 2*inferenceAging) != 2 {
		t.Fatal("unexpected priority")
	}
}

func TestInferenceContention(t *testing.T) {
	if os.Getenv("BRIDGE_TEST_QUEUED_PROCESS") == "1" {
		release, e := acquireInference(context.Background(), "interactive")
		if e != nil {
			t.Fatal(e)
		}
		release()
		return
	}
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	release, err := harnessModelLock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	child := exec.Command(os.Args[0], "-test.run=^TestInferenceContention$")
	child.Env = append(os.Environ(), "BRIDGE_TEST_QUEUED_PROCESS=1")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Process.Kill()
	awaitInferenceQueue(t, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		u, e := acquireInference(ctx, "epm")
		if u != nil {
			u()
		}
		done <- e
	}()
	order := awaitInferenceQueue(t, 2)
	if order[0].Role != "interactive" || order[1].Role != "epm" {
		t.Fatal(order)
	}
	child.Process.Kill()
	child.Wait()
	if awaitInferenceQueue(t, 1)[0].Role != "epm" {
		t.Fatal("dead head survived")
	}
	cancel()
	if e := <-done; !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	awaitInferenceQueue(t, 0)
}

func TestCompletionHonorsLegacyInferenceGate(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	release, err := harnessModelLock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	fakeOllama(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("completion bypassed the inference gate")
		return nil, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, _, _, _, err = ollamaCompletion(ctx, "http://localhost", "test", "", "prompt")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestInferenceWorkerWinsAgainstSustainedArrivals(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	add := func(role string, age time.Duration) {
		t.Helper()
		f, err := os.CreateTemp(dir, fmt.Sprintf("%019d.%d.%s.", now.Add(-age).UnixNano(), os.Getpid(), role))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
	}
	add("worker", 2*inferenceAging)
	for age := 2*inferenceAging - time.Millisecond; age > 0; age -= 200 * time.Millisecond {
		add("interactive", age)
		add("epm", age)
	}
	q, err := inferenceWaiters(dir, now)
	if err != nil || q[0].Role != "worker" || q[1].Priority != 2 || q[1].AgeMS < q[3].AgeMS {
		t.Fatalf("head=%+v err=%v", q[:4], err)
	}
}

func TestInferenceActiveAndIdleResidency(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	dir, err := modelStateDir()
	if err != nil {
		t.Fatal(err)
	}
	q, err := inferenceQueueDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	release, err := acquireInference(context.Background(), "dispatcher")
	if err != nil {
		t.Fatal(err)
	}
	role, err := inferenceOwner(dir, q)
	if err != nil || role != "dispatcher" {
		t.Fatal(role, err)
	}
	u, err := idleInferenceGate(dir)
	if err != nil || u != nil {
		t.Fatal("keeper competed with active request", err)
	}
	release()
	role, err = inferenceOwner(dir, q)
	if err != nil || role != "" {
		t.Fatal(role, err)
	}
	u, err = idleInferenceGate(dir)
	if err != nil || u != nil {
		t.Fatal("keeper ignored quiet period", err)
	}
}

func TestInferenceHonorsYieldReservation(t *testing.T) {
	t.Setenv("AGENT_BRIDGE_STATE_DIR", t.TempDir())
	state, err := modelStateDir()
	if err != nil {
		t.Fatal(err)
	}
	lease, err := createModelLease(state, "test")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		u, e := acquireInference(ctx, "dispatcher")
		if e == nil {
			u()
		}
		done <- e
	}()
	q := awaitInferenceQueue(t, 1)
	if q[0].Role != "dispatcher" {
		t.Fatal(q)
	}
	select {
	case <-done:
		t.Fatal("admitted during yield")
	case <-time.After(100 * time.Millisecond):
	}
	if err := os.Remove(lease); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
