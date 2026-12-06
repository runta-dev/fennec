package builddispatch

import (
	"context"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"fennec/internal/placement"
	"fennec/internal/proptest"
)

func gitFixture(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.test", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.test")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func newFixtureRepo(t *testing.T, repo string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, repo, "init", "-q")
	gitFixture(t, repo, "config", "commit.gpgsign", "false")
	gitFixture(t, repo, "config", "core.fsmonitor", "false")
	if err := os.WriteFile(filepath.Join(repo, "pkg", "a.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, repo, "add", "-A")
	gitFixture(t, repo, "commit", "-qm", "init")
}

// workerCommands syncs the checkout around dir to worker "box" and returns
// every command line it sends.
func workerCommands(t *testing.T, dir string) [][]string {
	t.Helper()
	t.Chdir(dir)
	s, err := takeSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var commands [][]string
	executor := runner{ssh: []string{"ssh"}, local: func(_ context.Context, argv []string, _, _ io.Writer) (int, error) {
		commands = append(commands, argv)
		return 0, nil
	}}
	executor.runWorker(context.Background(), placement.Worker{Alias: "box"}, s, false, []string{"true"}, io.Discard, io.Discard)
	return commands
}

// Every worktree of one repository, from any subdirectory and clean or dirty,
// pushes to the same mirror on the worker, and a different repository with
// the same folder name pushes to another one.
func TestPropertyWorktreesShareOneWorkerCacheKey(t *testing.T) {
	proptest.Run(t, 2, func(t *testing.T, r *rand.Rand) {
		mirror := func(dir string) string {
			for _, argv := range workerCommands(t, dir) {
				for _, arg := range argv {
					if strings.HasPrefix(arg, "box:") {
						return arg
					}
				}
			}
			t.Fatalf("nothing was pushed to the worker from %s", dir)
			return ""
		}
		name := proptest.Word(r, 50) + proptest.Pick(r, "", " copy", "#1", ".repo")
		repo := filepath.Join(t.TempDir(), name)
		newFixtureRepo(t, repo)
		dirs := []string{repo}
		for i := range 1 + r.Intn(2) {
			wt := filepath.Join(t.TempDir(), proptest.Pick(r, name, "wt"+strconv.Itoa(i), proptest.Word(r, 12)))
			gitFixture(t, repo, "worktree", "add", "-q", "--detach", wt, "HEAD")
			t.Cleanup(func() { _ = exec.Command("git", "-C", repo, "worktree", "remove", "--force", wt).Run() })
			if r.Intn(2) == 0 {
				if err := os.WriteFile(filepath.Join(wt, "pkg", "dirty.txt"), []byte(proptest.Word(r, 8)), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			dirs = append(dirs, wt)
		}
		want := mirror(repo)
		for _, dir := range dirs[1:] {
			if r.Intn(2) == 0 {
				dir = filepath.Join(dir, "pkg")
			}
			if got := mirror(dir); got != want {
				t.Fatalf("worktree %s pushes to %q, the repository to %q", dir, got, want)
			}
		}
		other := filepath.Join(t.TempDir(), name)
		newFixtureRepo(t, other)
		if got := mirror(other); got == want {
			t.Fatalf("an unrelated repository named %q shares mirror %q", name, want)
		}
	})
}
