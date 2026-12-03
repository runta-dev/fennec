package setup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// isolatedGit returns an environment that cannot see the real git configuration.
func isolatedGit(home string) []string {
	return []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "XDG_CONFIG_HOME=" + filepath.Join(home, ".xdg"), "GIT_TERMINAL_PROMPT=0"}
}

func writeGitConfig(t *testing.T, home, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLocalGitIdentityReadsOnlyTheGlobalConfigOfHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "other"))
	t.Setenv("GIT_AUTHOR_NAME", "Environment Person")
	writeGitConfig(t, home, "[user]\n\tname = Test Person\n\temail = person@example.test\n")
	got := LocalGitIdentity(context.Background(), home)
	if got != (GitIdentity{Name: "Test Person", Email: "person@example.test"}) {
		t.Fatalf("identity = %+v", got)
	}
}

func TestLocalGitIdentityRequiresBothFields(t *testing.T) {
	for _, config := range []string{"", "[user]\n\tname = Only Name\n", "[user]\n\temail = only@example.test\n", "[user]\n\tname = Bad\n\temail = not-an-address\n"} {
		home := t.TempDir()
		if config != "" {
			writeGitConfig(t, home, config)
		}
		if got := LocalGitIdentity(context.Background(), home); got != (GitIdentity{}) {
			t.Fatalf("config %q gave %+v", config, got)
		}
	}
}

func TestGitIdentityValidation(t *testing.T) {
	good := GitIdentity{Name: "A B", Email: "a@example.test"}
	if !good.Valid() {
		t.Fatal("good identity rejected")
	}
	for _, bad := range []GitIdentity{{}, {Name: "A"}, {Email: "a@example.test"}, {Name: "A\nB", Email: "a@example.test"}, {Name: "A", Email: "a b@example.test"}, {Name: "A", Email: "a@example.test\n"}, {Name: " A", Email: "a@example.test"}, {Name: "A<", Email: "a@example.test"}, {Name: strings.Repeat("a", 300), Email: "a@example.test"}} {
		if bad.Valid() {
			t.Fatalf("accepted %+v", bad)
		}
		if _, err := GitIdentityScript(bad); err == nil {
			t.Fatalf("script built for %+v", bad)
		}
	}
}

func runGitIdentityScript(t *testing.T, home string, identity GitIdentity) {
	t.Helper()
	script, err := GitIdentityScript(identity)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("sh", "-s")
	command.Env = isolatedGit(home)
	command.Stdin = strings.NewReader(script)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func gitOutput(t *testing.T, dir, home string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	command.Env = isolatedGit(home)
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A fresh runtime has no identity, so a bare commit fails; after the script it works.
func TestGitIdentityScriptMakesBareCommitWork(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, repo, home, "init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "f"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	gitOutput(t, repo, home, "add", "f")
	commit := exec.Command("git", "commit", "-q", "-m", "first")
	commit.Dir, commit.Env = repo, append(isolatedGit(home), "GIT_AUTHOR_NAME=", "GIT_COMMITTER_NAME=", "EMAIL=", "GIT_AUTHOR_EMAIL=", "GIT_COMMITTER_EMAIL=", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.useConfigOnly", "GIT_CONFIG_VALUE_0=true")
	if err := commit.Run(); err == nil {
		t.Fatal("commit succeeded without any identity")
	}
	identity := GitIdentity{Name: "O'Brien Test", Email: "obrien@example.test"}
	runGitIdentityScript(t, home, identity)
	gitOutput(t, repo, home, "commit", "-q", "-m", "first")
	if got := gitOutput(t, repo, home, "log", "-1", "--format=%an <%ae> | %cn <%ce>"); got != "O'Brien Test <obrien@example.test> | O'Brien Test <obrien@example.test>" {
		t.Fatalf("commit identity %q", got)
	}
}

func TestGitIdentityScriptNeverOverwritesExistingValues(t *testing.T) {
	home := t.TempDir()
	writeGitConfig(t, home, "[user]\n\tname = Existing Person\n")
	runGitIdentityScript(t, home, GitIdentity{Name: "Other Person", Email: "other@example.test"})
	if got := gitOutput(t, home, home, "config", "--global", "user.name"); got != "Existing Person" {
		t.Fatalf("name overwritten: %q", got)
	}
	if got := gitOutput(t, home, home, "config", "--global", "user.email"); got != "other@example.test" {
		t.Fatalf("missing email not filled: %q", got)
	}
	// A second run changes nothing.
	before, _ := os.ReadFile(filepath.Join(home, ".gitconfig"))
	runGitIdentityScript(t, home, GitIdentity{Name: "Third Person", Email: "third@example.test"})
	after, _ := os.ReadFile(filepath.Join(home, ".gitconfig"))
	if string(before) != string(after) {
		t.Fatalf("not idempotent:\n%s\n---\n%s", before, after)
	}
}

func TestGitIdentityScriptSkipsQuietlyWithoutGit(t *testing.T) {
	home := t.TempDir()
	script, err := GitIdentityScript(GitIdentity{Name: "A", Email: "a@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("/bin/sh", "-s")
	command.Env = []string{"HOME=" + home, "PATH=" + t.TempDir()}
	command.Stdin = strings.NewReader(script)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(home, ".gitconfig")); !os.IsNotExist(err) {
		t.Fatal("wrote config without git")
	}
}

func TestGitIdentityScriptHoldsNoCredentials(t *testing.T) {
	script, _ := GitIdentityScript(GitIdentity{Name: "A", Email: "a@example.test"})
	for _, forbidden := range []string{"token", "password", "credential"} {
		if strings.Contains(strings.ToLower(script), forbidden) {
			t.Fatal(forbidden)
		}
	}
}
