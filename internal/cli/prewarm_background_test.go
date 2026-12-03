package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func prewarmCandidate(t *testing.T) string {
	t.Helper()
	resources := filepath.Join(t.TempDir(), "incoming.app/Contents/Resources")
	if err := os.MkdirAll(resources, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"fennec-terminal-linux-amd64": "\x7fELF-amd64",
		"fennec-terminal-linux-arm64": "\x7fELF-arm64",
		"unrelated.txt":               "keep out",
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(resources, name), []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return resources
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		entry := info.Mode().String() + info.ModTime().String()
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += string(data)
		}
		out[rel] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func runPrewarm(t *testing.T, artifacts string, prewarm func(context.Context, string) error) {
	t.Helper()
	finished := make(chan struct{})
	if !startSessionPrewarmDone(artifacts, prewarm, func() { close(finished) }) {
		t.Fatal("prewarm was not started")
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("prewarm did not finish")
	}
}

func TestPrewarmReturnsWhileBlocked(t *testing.T) {
	artifacts := prewarmCandidate(t)
	release := make(chan struct{})
	started := make(chan struct{})
	finished := make(chan struct{})
	begin := time.Now()
	ok := startSessionPrewarmDone(artifacts, func(context.Context, string) error {
		close(started)
		<-release
		return nil
	}, func() { close(finished) })
	if !ok {
		t.Fatal("prewarm was not started")
	}
	if elapsed := time.Since(begin); elapsed > time.Second {
		t.Fatalf("start blocked for %v", elapsed)
	}
	<-started
	close(release)
	<-finished
}

func TestPrewarmUsesPrivateCopyAndLeavesCandidateUntouched(t *testing.T) {
	artifacts := prewarmCandidate(t)
	before := snapshotTree(t, artifacts)
	var seen string
	var seenFiles map[string][]byte
	var mode os.FileMode
	runPrewarm(t, artifacts, func(_ context.Context, dir string) error {
		seen = dir
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		mode = info.Mode().Perm()
		seenFiles = map[string][]byte{}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				return err
			}
			seenFiles[entry.Name()] = data
		}
		return nil
	})
	if seen == "" || seen == artifacts || strings.HasPrefix(seen, filepath.Dir(filepath.Dir(artifacts))) {
		t.Fatalf("prewarm directory %q is not outside the candidate %q", seen, artifacts)
	}
	if mode != 0o700 {
		t.Fatalf("private directory mode = %o", mode)
	}
	if len(seenFiles) != 2 || !bytes.Equal(seenFiles["fennec-terminal-linux-amd64"], []byte("\x7fELF-amd64")) || !bytes.Equal(seenFiles["fennec-terminal-linux-arm64"], []byte("\x7fELF-arm64")) {
		t.Fatalf("copied files = %v", seenFiles)
	}
	after := snapshotTree(t, artifacts)
	if len(before) != len(after) {
		t.Fatalf("candidate changed: %v -> %v", before, after)
	}
	for name, entry := range before {
		if after[name] != entry {
			t.Fatalf("candidate entry %s changed", name)
		}
	}
}

func TestPrewarmErrorAndPanicDoNotPropagate(t *testing.T) {
	artifacts := prewarmCandidate(t)
	runPrewarm(t, artifacts, func(context.Context, string) error { return errors.New("upload failed") })
	runPrewarm(t, artifacts, func(context.Context, string) error { panic("boom") })
	// The guard is released after a panic, so a later prewarm still runs.
	runPrewarm(t, artifacts, func(context.Context, string) error { return nil })
}

func TestPrewarmRemovesPrivateCopyWhenDone(t *testing.T) {
	artifacts := prewarmCandidate(t)
	var seen string
	runPrewarm(t, artifacts, func(_ context.Context, dir string) error {
		seen = dir
		return nil
	})
	if _, err := os.Stat(seen); !os.IsNotExist(err) {
		t.Fatalf("private copy still present: %v", err)
	}
}

func TestPrewarmSkippedWhileAnotherRuns(t *testing.T) {
	artifacts := prewarmCandidate(t)
	release := make(chan struct{})
	started := make(chan struct{})
	finished := make(chan struct{})
	if !startSessionPrewarmDone(artifacts, func(context.Context, string) error {
		close(started)
		<-release
		return nil
	}, func() { close(finished) }) {
		t.Fatal("first prewarm was not started")
	}
	<-started
	called := false
	if startSessionPrewarmDone(artifacts, func(context.Context, string) error { called = true; return nil }, nil) {
		t.Fatal("second prewarm should be skipped")
	}
	close(release)
	<-finished
	if called {
		t.Fatal("skipped prewarm ran")
	}
}

func TestPrewarmCopyFailureIsNotAnError(t *testing.T) {
	called := false
	if startSessionPrewarmDone(filepath.Join(t.TempDir(), "missing"), func(context.Context, string) error { called = true; return nil }, nil) {
		t.Fatal("prewarm started without artifacts")
	}
	if called {
		t.Fatal("prewarm ran without artifacts")
	}
	// The guard is free again.
	runPrewarm(t, prewarmCandidate(t), func(context.Context, string) error { return nil })
}
