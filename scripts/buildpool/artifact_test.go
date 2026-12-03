package buildpool

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestArtifactReuseRequiresMainAncestryAndMatchingMode(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", root}, args...)...)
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
	git("update-ref", "refs/remotes/origin/main", batch)
	git("checkout", "--detach", base)
	git("commit", "--allow-empty", "-qm", "unmerged")
	unmerged := git("rev-parse", "HEAD")
	for _, sha := range []string{batch, unmerged} {
		directory := filepath.Join(root, ".fennec-build-artifacts", sha+"-desktop1")
		if err := os.MkdirAll(filepath.Join(directory, "Fennec.app"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "commit"), []byte(sha), 0600); err != nil {
			t.Fatal(err)
		}
	}
	script, err := filepath.Abs("../macos-build-artifact.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"0", "1"} {
		command := exec.Command("sh", "-eu", "-c", `. "$1"; pool_dir="$2"; pool_base="$2/build"; source_repo="$2"; sha="$3"; desktop="$4"; artifact_acquire; printf '%s' "$sha"; artifact_release`, "artifact-test", script, root, base, mode)
		output, err := command.CombinedOutput()
		want := base
		if mode == "1" {
			want = batch
		}
		if err != nil || string(output) != want {
			t.Fatalf("mode %s: %v %s, want %s", mode, err, output, want)
		}
	}
}

func TestConcurrentRequestsPublishOneImmutableArtifact(t *testing.T) {
	root := t.TempDir()
	script, err := filepath.Abs("../macos-build-artifact.sh")
	if err != nil {
		t.Fatal(err)
	}
	application := filepath.Join(root, "input", "Fennec.app")
	if err := os.MkdirAll(application, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(application, "payload"), []byte("signed-build"), 0600); err != nil {
		t.Fatal(err)
	}
	var commands []*exec.Cmd
	var outputs []*bytes.Buffer
	for range 2 {
		command := exec.Command("sh", "-eu", "-c", `. "$1"; pool_dir="$2"; pool_base="$2/build"; sha=abc123; desktop=1; app="$2/input/Fennec.app"; artifact_acquire; if [ ! -d "$artifact_dir" ]; then sleep 0.2; artifact_publish; echo built >> "$pool_dir/builds"; fi; artifact_release`, "artifact-test", script, root)
		output := new(bytes.Buffer)
		command.Stdout, command.Stderr = output, output
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = command.Process.Kill() })
		commands = append(commands, command)
		outputs = append(outputs, output)
	}
	for index, command := range commands {
		if err := command.Wait(); err != nil {
			t.Fatalf("producer: %v %s", err, outputs[index])
		}
	}
	builds, err := os.ReadFile(filepath.Join(root, "builds"))
	if err != nil || strings.Count(string(builds), "built") != 1 {
		t.Fatalf("duplicate builds: %v %s", err, builds)
	}
	artifact := filepath.Join(root, ".fennec-build-artifacts", "abc123-desktop1")
	data, err := os.ReadFile(filepath.Join(artifact, "Fennec.app", "payload"))
	if err != nil || string(data) != "signed-build" {
		t.Fatalf("artifact: %v %s", err, data)
	}
	if err := os.WriteFile(filepath.Join(application, "payload"), []byte("new-build"), 0600); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(artifact, "Fennec.app", "payload"))
	if err != nil || string(data) != "signed-build" {
		t.Fatalf("next build changed published artifact: %v %s", err, data)
	}
}
