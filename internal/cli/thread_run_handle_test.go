package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// FEN-862: a Mac thread run gets fennec-terminal on PATH as a wrapper for the
// app's executable, so its thread commands match the cloud's.
func TestThreadCommandBinWrapsTheAppExecutable(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(t.TempDir(), "Fennec's app", "fennec")
	os.MkdirAll(filepath.Dir(exe), 0700)
	os.WriteFile(exe, []byte("#!/bin/sh\nprintf '%s|' \"$@\"\n"), 0700)
	dir, err := threadCommandBin(home, exe)
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(dir, "fennec-terminal")
	info, err := os.Stat(wrapper)
	if err != nil || info.Mode().Perm()&0100 == 0 {
		t.Fatal(info, err)
	}
	out, err := exec.Command(wrapper, "thread", "reply", "done", "a reason").Output()
	if err != nil || string(out) != "thread|reply|done|a reason|" {
		t.Fatalf("%q %v", out, err)
	}
	// Unchanged: left alone. The app moved: rewritten.
	before, _ := os.Stat(wrapper)
	if again, err := threadCommandBin(home, exe); err != nil || again != dir {
		t.Fatal(again, err)
	}
	if after, _ := os.Stat(wrapper); !os.SameFile(before, after) {
		t.Fatal("rewrote an unchanged wrapper")
	}
	moved := filepath.Join(t.TempDir(), "fennec")
	os.WriteFile(moved, []byte("#!/bin/sh\necho moved\n"), 0700)
	if _, err := threadCommandBin(home, moved); err != nil {
		t.Fatal(err)
	}
	if out, _ := exec.Command(wrapper).Output(); string(out) != "moved\n" {
		t.Fatalf("%q", out)
	}
}

func TestFenThreadHelpNeedsNoDaemon(t *testing.T) {
	var out bytes.Buffer
	if err := fenThreadCommand([]string{"--scope", "local", "help", "threads"}, &out); err != nil || !strings.Contains(out.String(), "thread merge") {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := fenThreadCommand([]string{"help", "form"}, &out); err != nil || !strings.Contains(out.String(), "Field kinds") {
		t.Fatal(err, out.String())
	}
}
