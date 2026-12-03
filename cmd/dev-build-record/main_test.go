package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoverageUsesAncestryAndPreservesRequestTime(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", repo}, args...)...)
		command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.test", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.test")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "-q")
	git("commit", "--allow-empty", "-qm", "base")
	base := git("rev-parse", "HEAD")
	git("commit", "--allow-empty", "-qm", "batch")
	batch := git("rev-parse", "HEAD")
	git("checkout", "--detach", base)
	git("commit", "--allow-empty", "-qm", "unmerged")
	unmerged := git("rev-parse", "HEAD")
	state := t.TempDir()
	invoke := func(args ...string) {
		t.Helper()
		if err := run(append([]string{"--state", state, "--repo", repo}, args...)); err != nil {
			t.Fatal(err)
		}
	}
	invoke("--event", "request", "--sha", base, "--thread", "FEN-720")
	before, err := os.ReadFile(filepath.Join(state, "requests", "FEN-720.json"))
	if err != nil {
		t.Fatal(err)
	}
	invoke("--event", "request", "--sha", base, "--thread", "FEN-720")
	after, err := os.ReadFile(filepath.Join(state, "requests", "FEN-720.json"))
	if err != nil || string(before) != string(after) {
		t.Fatalf("request timestamp changed: %v", err)
	}
	invoke("--event", "request", "--sha", unmerged, "--thread", "FEN-792")
	invoke("--event", "finish", "--sha", batch, "--cache", "warm", "--started", "1700000000")
	invoke("--event", "finish", "--sha", batch, "--preempted", "--exit-code", "143")
	data, err := os.ReadFile(filepath.Join(state, "builds.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("records: %s", data)
	}
	var success, cancelled record
	if err := json.Unmarshal([]byte(lines[0]), &success); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &cancelled); err != nil {
		t.Fatal(err)
	}
	if strings.Join(success.CoveredThreads, ",") != "FEN-720" || success.DurationMS <= 0 {
		t.Fatalf("coverage: %+v", success)
	}
	if len(cancelled.CoveredThreads) != 0 || !cancelled.Preempted {
		t.Fatalf("cancelled coverage: %+v", cancelled)
	}
}

func TestRejectsInvalidRecordBeforeWriting(t *testing.T) {
	state := t.TempDir()
	if err := run([]string{"--state", state, "--event", "start", "--sha", "not-a-sha"}); err == nil {
		t.Fatal("accepted invalid SHA")
	}
	if _, err := os.Stat(filepath.Join(state, "builds.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("unexpected record: %v", err)
	}
}
