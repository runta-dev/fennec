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
		if err := os.WriteFile(filepath.Join(artifacts, "fennec-terminal-linux-"+arch), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	binary := filepath.Join(home, ".local/fennec/terminal", digest, "fennec-terminal")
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
