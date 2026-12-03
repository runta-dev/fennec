package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeTest(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func fingerprint(t *testing.T, dir, unit string, at time.Time) {
	t.Helper()
	path := filepath.Join(dir, "desktop/target/release/.fingerprint", unit, "invoked.timestamp")
	writeTest(t, path, "")
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestAttributeNamesTriggeringCommits(t *testing.T) {
	dir := t.TempDir()
	gitTest(t, dir, "init", "-q")
	writeTest(t, filepath.Join(dir, "desktop/Cargo.toml"), "[package]\nname = \"fennec-desktop\"\n\n[dependencies]\nname = \"ignored\"\n")
	writeTest(t, filepath.Join(dir, "desktop/src/main.rs"), "fn main() {}\n")
	writeTest(t, filepath.Join(dir, "desktop/vendor/gpui-pre/Cargo.toml"), "[package]\nname = \"gpui-pre\"\n")
	writeTest(t, filepath.Join(dir, "desktop/vendor/gpui-pre/src/lib.rs"), "\n")
	writeTest(t, filepath.Join(dir, "website/index.html"), "\n")
	gitTest(t, dir, "add", ".")
	gitTest(t, dir, "commit", "-qm", "base")
	previous := gitTest(t, dir, "rev-parse", "HEAD")
	writeTest(t, filepath.Join(dir, "website/index.html"), "changed\n")
	gitTest(t, dir, "commit", "-qam", "website only")
	writeTest(t, filepath.Join(dir, "desktop/vendor/gpui-pre/src/lib.rs"), "// changed\n")
	gitTest(t, dir, "commit", "-qam", "touch gpui")
	trigger := gitTest(t, dir, "rev-parse", "HEAD")

	start := time.Now()
	fingerprint(t, dir, "gpui-pre-0123456789abcdef", start.Add(time.Second))
	fingerprint(t, dir, "fennec-desktop-fedcba9876543210", start.Add(2*time.Second))
	fingerprint(t, dir, "serde-1111111111111111", start.Add(-time.Hour))

	result := attribute(dir, dir, previous, trigger, start)
	if result.Verdict != verdictSource || result.Commits != 2 || result.RebuiltUnits != 2 {
		t.Fatalf("unexpected attribution %+v", result)
	}
	if len(result.Triggers) != 1 || result.Triggers[0].SHA != trigger || strings.Join(result.Triggers[0].Crates, ",") != "gpui-pre" {
		t.Fatalf("expected only the gpui commit to trigger gpui-pre: %+v", result.Triggers)
	}
	if strings.Join(result.Indirect, ",") != "fennec-desktop" {
		t.Fatalf("the dependent crate is rebuilt without a direct change: %+v", result.Indirect)
	}

	// Same rebuilds but no commit touched them: the environment (path, mtime,
	// toolchain) caused the recompile.
	unrelated := attribute(dir, dir, gitTest(t, dir, "rev-parse", "HEAD~1"), gitTest(t, dir, "rev-parse", "HEAD~1"), start)
	if unrelated.Verdict != verdictEnvironment {
		t.Fatalf("expected environment verdict, got %+v", unrelated)
	}
	if fresh := attribute(dir, dir, "", trigger, start); fresh.Verdict != verdictNewWorktree {
		t.Fatalf("expected new worktree verdict, got %+v", fresh)
	}
	if quiet := attribute(dir, dir, previous, trigger, start.Add(time.Hour)); quiet.Verdict != verdictNone || quiet.Commits != 2 {
		t.Fatalf("expected no recompile, got %+v", quiet)
	}
}

func TestCratesTouchedPrefersDeepestCrateAndSubmodulePointers(t *testing.T) {
	crates := map[string]string{"fennec-desktop": "desktop", "gpui-pre": "desktop/vendor/gpui-pre", "herdr-core": "desktop/vendor/herdr-core/core"}
	if got := cratesTouched("desktop/vendor/gpui-pre/src/a.rs", crates); strings.Join(got, ",") != "gpui-pre" {
		t.Fatalf("got %v", got)
	}
	if got := cratesTouched("desktop/vendor/herdr-core", crates); strings.Join(got, ",") != "herdr-core" {
		t.Fatalf("submodule pointer: got %v", got)
	}
	if got := cratesTouched("website/a.html", crates); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
