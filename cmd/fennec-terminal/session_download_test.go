package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The real entry point: `fennec-terminal session-download` streams a
// workspace file and reports refusals as one JSON line plus the table's exit
// code, with the home directory taken from the environment.
func TestSessionDownloadSubcommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	session := "quiet-meadow"
	workspace := filepath.Join(home, ".fen", session)
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "a.mbox"), []byte("patch"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, string, int) {
		cmd := exec.Command(os.Args[0], append([]string{"session-download"}, args...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		code := 0
		if err := cmd.Run(); err != nil {
			exit, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatal(err)
			}
			code = exit.ExitCode()
		}
		return stdout.String(), stderr.String(), code
	}
	stdout, stderr, code := run("--session", session, "--max-bytes", "1024", "--", "a.mbox")
	if code != 0 || stderr != "" || !strings.HasPrefix(stdout, `{"fennec_download":1,"path":"a.mbox","bytes":5}`+"\npatch{\"sha256\":\"") {
		t.Fatalf("code %d stdout %q stderr %q", code, stdout, stderr)
	}
	for _, c := range []struct {
		args []string
		code int
		name string
	}{
		{[]string{"--session", session, "--", "../x"}, 2, "invalid_input"},
		{[]string{"--session", session, "--", "missing"}, 4, "not_found"},
		{[]string{"--session", session, "--max-bytes", "4", "--", "a.mbox"}, 2, "too_large"},
	} {
		stdout, stderr, code := run(c.args...)
		var failure struct{ Error struct{ Code string } }
		if code != c.code || stdout != "" || json.Unmarshal([]byte(stderr), &failure) != nil || failure.Error.Code != c.name {
			t.Fatalf("%v: code %d stdout %q stderr %q", c.args, code, stdout, stderr)
		}
	}
}
