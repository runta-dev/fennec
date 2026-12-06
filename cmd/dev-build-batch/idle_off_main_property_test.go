package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Once main's package is built, requests for commits that are not on main
// (rebased or unpublished work) never keep the controller from releasing
// admission, and nothing is dispatched for them.
func TestPropertyOffMainRequestsNeverHoldTheBatchOpen(t *testing.T) {
	proptest.Run(t, 3, func(t *testing.T, r *rand.Rand) {
		repo, git := mainRepo(t, r)
		state := t.TempDir()
		mainSHA := git("rev-parse", "HEAD")
		finish := map[string]any{"event": "finish", "source_sha": mainSHA, "build_id": "fixture", "exit_code": 0, "desktop": true, "artifact": repo, "at": time.Now().UTC().Format(time.RFC3339)}
		line, _ := json.Marshal(finish)
		if err := os.WriteFile(filepath.Join(state, "builds.jsonl"), append(line, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(state, "requests"), 0o700); err != nil {
			t.Fatal(err)
		}
		offMain := 1 + r.Intn(4)
		for i := range offMain + r.Intn(3) {
			sha := mainSHA
			if i < offMain {
				sha = git("commit-tree", mainSHA+"^{tree}", "-p", mainSHA, "-m", proptest.Word(r, 8))
			}
			data, _ := json.Marshal(request{Thread: fmt.Sprintf("FEN-%d", 1+i), SHA: sha, QueuedAt: time.Now().Add(-time.Duration(r.Intn(3600)) * time.Second)})
			if err := os.WriteFile(filepath.Join(state, "requests", fmt.Sprintf("r%d.json", i)), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		installer := filepath.Join(t.TempDir(), "install.sh")
		if err := os.WriteFile(installer, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		control := controller{Repo: repo, State: state, Installer: installer, Slots: 1, Estimate: time.Minute, Poll: 10 * time.Millisecond, Threshold: 0.3, IdleExit: time.Duration(20+r.Intn(40)) * time.Millisecond}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := control.run(ctx); err != nil || ctx.Err() != nil {
			t.Fatalf("%d off-main requests held the batch open: %v", offMain, err)
		}
		idle := 0
		for _, event := range batchEvents(t, state) {
			switch event["event"] {
			case "dispatched":
				t.Fatalf("dispatched a build for off-main requests: %v", event)
			case "idle_exit":
				idle++
			}
		}
		if idle != 1 {
			t.Fatalf("%d idle exits", idle)
		}
	})
}
