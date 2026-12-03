package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPreemptionBoundary(t *testing.T) {
	started := time.Now()
	for _, sample := range []struct {
		elapsed  time.Duration
		expected bool
	}{
		{-time.Second, false}, {0, true}, {29 * time.Second, true}, {30 * time.Second, false}, {99 * time.Second, false},
	} {
		if got := shouldPreempt(started, started.Add(sample.elapsed), 100*time.Second, .30); got != sample.expected {
			t.Fatalf("elapsed %s: %v", sample.elapsed, got)
		}
	}
	if shouldPreempt(started, started, 0, .30) {
		t.Fatal("preempted without an estimate")
	}
}

func TestPendingRequiresSuccessfulDesktopArtifactOnMain(t *testing.T) {
	repo, state := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", repo}, args...)...)
		command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.test", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.test")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git: %v %s", err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "-q")
	git("commit", "--allow-empty", "-qm", "request")
	base := git("rev-parse", "HEAD")
	git("commit", "--allow-empty", "-qm", "batch")
	batch := git("rev-parse", "HEAD")
	git("update-ref", "refs/remotes/origin/main", batch)
	git("commit", "--allow-empty", "-qm", "not-pushed")
	unmerged := git("rev-parse", "HEAD")
	if err := os.MkdirAll(filepath.Join(state, "requests"), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(request{Thread: "FEN-790", SHA: base, QueuedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "requests", "FEN-790.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	control := controller{Repo: repo, State: state}
	for _, sample := range []struct {
		name    string
		entry   artifactRecord
		waiting int
	}{
		{"native-only", artifactRecord{Event: "finish", SHA: batch, Artifact: repo}, 1},
		{"start-only", artifactRecord{Event: "start", SHA: batch, Artifact: repo, Desktop: true}, 1},
		{"failed", artifactRecord{Event: "finish", SHA: batch, Artifact: repo, Desktop: true, ExitCode: 1}, 1},
		{"preempted", artifactRecord{Event: "finish", SHA: batch, Artifact: repo, Desktop: true, Preempted: true}, 1},
		{"unmerged", artifactRecord{Event: "finish", SHA: unmerged, Artifact: repo, Desktop: true}, 1},
		{"missing", artifactRecord{Event: "finish", SHA: batch, Artifact: filepath.Join(repo, "missing"), Desktop: true}, 1},
		{"success", artifactRecord{Event: "finish", SHA: batch, Artifact: repo, Desktop: true}, 0},
	} {
		t.Run(sample.name, func(t *testing.T) {
			data, err := json.Marshal(sample.entry)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(state, "builds.jsonl"), append(data, '\n'), 0600); err != nil {
				t.Fatal(err)
			}
			queue, err := control.pending(context.Background())
			if err != nil || len(queue.Waiting) != sample.waiting {
				t.Fatalf("pending: %v %v", queue.Waiting, err)
			}
			failed := 0
			if sample.name == "failed" {
				failed = 1
			}
			if queue.Failed[batch] != failed {
				t.Fatalf("failed builds of %s: %d", batch, queue.Failed[batch])
			}
			covered, err := control.mainCovered(context.Background(), batch, queue.Artifacts)
			if err != nil || covered != (sample.waiting == 0) {
				t.Fatalf("main covered: %t %v", covered, err)
			}
		})
	}
}

func TestCancellationOnlyStopsOwnedProcessGroup(t *testing.T) {
	start := func() *attempt {
		t.Helper()
		command := exec.Command("sh", "-c", "sleep 60")
		command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		build := &attempt{Process: command, Done: make(chan struct{}), PreemptFile: filepath.Join(t.TempDir(), "preempted")}
		go func() { _ = command.Wait(); close(build.Done) }()
		t.Cleanup(func() { _ = terminate(build); <-build.Done })
		return build
	}
	owned, unrelated := start(), start()
	control := controller{}
	if err := control.stop(owned); err != nil {
		t.Fatal(err)
	}
	select {
	case <-owned.Done:
	case <-time.After(7 * time.Second):
		t.Fatal("owned process still running")
	}
	select {
	case <-unrelated.Done:
		t.Fatal("unrelated process stopped")
	default:
	}
	if _, err := os.Stat(owned.PreemptFile); err != nil {
		t.Fatal(err)
	}
}

func TestFailedMainHeadIsNotRebuiltInALoop(t *testing.T) {
	now := time.Now()
	queue := queueState{Failed: map[string]int{"a": 1, "b": 1, "c": 2}, LastFailed: map[string]time.Time{"a": now.Add(-time.Minute), "b": now.Add(-retryFailedAfter - time.Second), "c": now.Add(-time.Hour)}}
	if !queue.blocked("a", now) || queue.blocked("b", now) || !queue.blocked("c", now) || queue.blocked("d", now) {
		t.Fatal("one recent failure blocks briefly, one old failure retries once, two failures block until main moves")
	}
}
