package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// mainRepo creates a repository whose origin/main is its last commit.
func mainRepo(t *testing.T, r *rand.Rand) (repo string, git func(args ...string) string) {
	repo = t.TempDir()
	git = func(args ...string) string {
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
	git("config", "commit.gpgsign", "false")
	for range 1 + r.Intn(3) {
		git("commit", "--allow-empty", "-qm", proptest.Word(r, 8))
	}
	git("update-ref", "refs/remotes/origin/main", git("rev-parse", "HEAD"))
	return repo, git
}

func batchEvents(t *testing.T, state string) []map[string]any {
	data, err := os.ReadFile(filepath.Join(state, "batch-events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	return events
}

// Whatever a lone main build ends with, the controller marks it infra exactly
// when it died before recording a result, dispatches main once, and releases
// admission once nothing waits.
func TestPropertyBatchControllerSettlesEveryBuildOutcome(t *testing.T) {
	proptest.Run(t, 2, func(t *testing.T, r *rand.Rand) {
		for _, outcome := range []string{"infra", "compile", "success"} {
			t.Run(outcome, func(t *testing.T) {
				repo, _ := mainRepo(t, r)
				state := t.TempDir()
				record, exit := "", 128
				switch outcome {
				case "compile":
					record, exit = `{"event":"finish","source_sha":"'"$4"'","build_id":"'"$FENNEC_DEV_BUILD_ID"'","exit_code":1,"desktop":true,"failure_reason":"compile","at":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1
				case "success":
					record, exit = `{"event":"finish","source_sha":"'"$4"'","build_id":"'"$FENNEC_DEV_BUILD_ID"'","exit_code":0,"desktop":true,"artifact":"`+repo+`","at":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 0
				}
				script := "#!/bin/sh\n"
				if record != "" {
					script += "echo '" + record + "' >> \"$FENNEC_DEV_STATE_DIR/builds.jsonl\"\n"
				}
				script += fmt.Sprintf("exit %d\n", exit)
				installer := filepath.Join(t.TempDir(), "install.sh")
				if err := os.WriteFile(installer, []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
				control := controller{Repo: repo, State: state, Installer: installer, Slots: 1, Estimate: time.Minute, Poll: 10 * time.Millisecond, Threshold: 0.3, IdleExit: time.Duration(20+r.Intn(40)) * time.Millisecond}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := control.run(ctx); err != nil {
					t.Fatalf("controller did not release admission: %v", err)
				}
				dispatched, completed, idle := 0, 0, 0
				for _, event := range batchEvents(t, state) {
					switch event["event"] {
					case "dispatched":
						dispatched++
					case "idle_exit":
						idle++
					case "completed":
						completed++
						if infra := event["failure_kind"] == "infra"; infra != (outcome == "infra") {
							t.Fatalf("marked infra=%v: %v", infra, event)
						}
					}
				}
				if dispatched != 1 || completed != 1 || idle != 1 {
					t.Fatalf("%d dispatched, %d completed, %d idle exits", dispatched, completed, idle)
				}
			})
		}
	})
}
