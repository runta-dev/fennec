package setup

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalledTerminalStartsExactPrewarmedBinary(t *testing.T) {
	home, artifacts := t.TempDir(), t.TempDir()
	data := []byte("#!/bin/sh\nprintf 'ready:%s' \"$*\"\n")
	for _, arch := range []string{"amd64", "arm64"} {
		if err := os.WriteFile(filepath.Join(artifacts, "fennec-server-linux-"+arch), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	binary := filepath.Join(home, ".local/fennec/terminal", digest, "fennec-server")
	if err := os.MkdirAll(filepath.Dir(binary), 0700); err != nil {
		t.Fatal(err)
	}
	core := filepath.Join(home, ".local/bin/herdr-core")
	if err := os.MkdirAll(filepath.Dir(core), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(core, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	script, err := InstalledTerminalCommand(artifacts, 11)
	if err != nil {
		t.Fatal(err)
	}
	run := func() (string, error) {
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if _, err := run(); err == nil {
		t.Fatal("missing binary was accepted")
	}
	if err := os.WriteFile(binary, data, 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err != nil || out != "ready:serve --protocol=11" {
		t.Fatalf("%q: %v", out, err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho stale\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err == nil || strings.Contains(out, "stale") {
		t.Fatalf("corrupt binary executed: %q %v", out, err)
	}
	if err := os.WriteFile(binary, data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(core, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); err == nil {
		t.Fatal("stopped session service was accepted")
	}
}

// FEN-656: serve ensures fennec-sessions.service at whatever the stable link
// resolves to, so the link must name the new binary before serve starts.
func TestInstalledTerminalSwitchesLinkBeforeServe(t *testing.T) {
	home, artifacts := t.TempDir(), t.TempDir()
	data := []byte(`#!/bin/sh
[ ! -L "$HOME/.local/fennec/bin/fennec-terminal" ] || exit 1
printf 'link:%s' "$(readlink "$HOME/.local/fennec/bin/fennec-server")"
`)
	for _, arch := range []string{"amd64", "arm64"} {
		if err := os.WriteFile(filepath.Join(artifacts, "fennec-server-linux-"+arch), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	binary := filepath.Join(home, ".local/fennec/terminal", digest, "fennec-server")
	previous := filepath.Join(home, ".local/fennec/terminal/previous/fennec-terminal")
	link := filepath.Join(home, ".local/fennec/bin/fennec-server")
	core := filepath.Join(home, ".local/bin/herdr-core")
	for _, dir := range []string{filepath.Dir(binary), filepath.Dir(previous), filepath.Dir(link), filepath.Dir(core)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string][]byte{binary: data, previous: []byte("#!/bin/sh\necho previous\n"), core: []byte("#!/bin/sh\nexit 0\n")} {
		if err := os.WriteFile(path, content, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// A prewarmed upgrade: the link still names the running version.
	if err := os.Symlink(previous, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(previous, filepath.Join(home, ".local/fennec/bin/fennec-terminal")); err != nil {
		t.Fatal(err)
	}
	script, err := InstalledTerminalCommand(artifacts, 11)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "link:"+binary {
		t.Fatalf("serve started before the link switched: %q %v", out, err)
	}
	if entry, err := os.Readlink(filepath.Join(home, ".local/bin/fennec-escalate")); err != nil || entry != link {
		t.Fatalf("fennec-escalate: %q %v", entry, err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(link), ".terminal-ready-*")); len(leftovers) != 0 {
		t.Fatalf("temporary links left: %v", leftovers)
	}
}
