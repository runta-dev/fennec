package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPushToInstallableUsesVerifiedPushTimes(t *testing.T) {
	repo, state := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", repo}, args...)...)
		command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "-q")
	git("commit", "--allow-empty", "-qm", "one")
	first := git("rev-parse", "HEAD")
	git("commit", "--allow-empty", "-qm", "two")
	second := git("rev-parse", "HEAD")
	git("commit", "--allow-empty", "-qm", "three")
	third := git("rev-parse", "HEAD")

	now := time.Now().Truncate(time.Second)
	lines := func(path string, values ...any) {
		var out []byte
		for _, value := range values {
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			out = append(append(out, data...), '\n')
		}
		if err := os.WriteFile(filepath.Join(state, path), out, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// first: pushed 30m ago, its own artifact 4m later.
	// second: pushed 20m ago, covered by the artifact of third, 2m after third's push.
	// third: pushed 15m ago.
	// A 12-minute-old push of an unbuilt commit counts as a lower-bound sample.
	lines("pushes.jsonl",
		push{After: first, PushedAt: now.Add(-30 * time.Minute)},
		push{After: second, PushedAt: now.Add(-20 * time.Minute)},
		push{After: third, PushedAt: now.Add(-15 * time.Minute)},
		push{After: strings.Repeat("a", 40), PushedAt: now.Add(-12 * time.Minute)},
	)
	finish := func(sha string, at time.Time, duration int64, exit int) map[string]any {
		return map[string]any{"event": "finish", "at": at, "source_sha": sha, "build_id": sha[:6] + at.String(), "duration_ms": duration, "cache_state": "warm", "exit_code": exit, "desktop": true,
			"compile": map[string]any{"verdict": "source", "rebuilt_units": 3, "triggers": []any{map[string]any{"sha": sha, "subject": "touch", "crates": []string{"gpui-pre"}}}}}
	}
	lines("builds.jsonl",
		finish(first, now.Add(-26*time.Minute), 60000, 0),
		finish(second, now.Add(-19*time.Minute), 400000, 1),
		finish(third, now.Add(-13*time.Minute), 30000, 0),
	)
	guardLog := filepath.Join(state, "guard.jsonl")
	guardLine := func(at time.Time, path string, size, free int64) map[string]any {
		return map[string]any{"schema": 1, "at": at.Format(time.RFC3339), "path": path, "size_kib": size, "free_before_kib": free}
	}
	lines("guard.jsonl",
		guardLine(now.Add(-40*time.Minute), "/a", 100, 9000),
		guardLine(now.Add(-40*time.Minute), "/b", 50, 8000),
		guardLine(now.Add(-5*time.Minute), "/c", 10, 7000),
		guardLine(now.Add(-3*time.Hour), "/old", 999, 1),
	)
	output, err := exec.Command("go", "run", ".", "--state", state, "--repo", repo, "--window", "1h", "--disk-guard", guardLog).Output()
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	var summary struct {
		P95      int64          `json:"push_to_installable_p95_ms"`
		Samples  int            `json:"push_to_installable_samples"`
		Pending  int            `json:"pushes_pending"`
		Over     int            `json:"pushes_pending_over_target"`
		Verdicts map[string]int `json:"compile_verdicts"`
		Slow     []any          `json:"slow_builds"`
		Guard    diskGuard      `json:"disk_guard"`
	}
	if err := json.Unmarshal(output, &summary); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	// Samples: 4m, 7m (second via third's artifact), 2m, and 12m pending.
	if summary.Samples != 4 || summary.Pending != 1 || summary.Over != 1 {
		t.Fatalf("unexpected samples: %s", output)
	}
	if summary.P95 < (12*time.Minute).Milliseconds() || summary.P95 > (13*time.Minute).Milliseconds() {
		t.Fatalf("p95 must include the overdue pending push: %s", output)
	}
	if summary.Guard.Runs != 2 || summary.Guard.Removals != 3 || summary.Guard.FreedKiB != 160 || *summary.Guard.MinFreeKiB != 7000 {
		t.Fatalf("disk guard summary: %s", output)
	}
	if summary.Verdicts["source"] != 3 || len(summary.Slow) != 1 {
		t.Fatalf("attribution summary: %s", output)
	}

	report, err := exec.Command("go", "run", ".", "--state", state, "--repo", repo, "--window", "1h", "--format", "perf-guard").Output()
	if err != nil {
		t.Fatal(err)
	}
	var guard struct {
		Kind    string `json:"kind"`
		Metrics map[string]struct {
			Values []float64 `json:"values"`
		} `json:"metrics"`
	}
	if err := json.Unmarshal(report, &guard); err != nil || guard.Kind != "build_pipeline" {
		t.Fatalf("%v %s", err, report)
	}
	if len(guard.Metrics["build.push_to_installable_s"].Values) != 4 || len(guard.Metrics["build.warm_build_s"].Values) != 2 {
		t.Fatalf("perf-guard metrics: %s", report)
	}
}
