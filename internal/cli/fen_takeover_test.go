package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/launcher"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFenTakeoverDryRunPrintsPlanWithoutCallingControl(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(bin, "codex")
	if err := os.WriteFile(entry, []byte("#!/bin/sh\necho codex\n"), 0700); err != nil {
		t.Fatal(err)
	}

	oldEntry, oldHome, oldCall := takeoverEntryPath, takeoverUserHomeDir, takeoverCallControl
	t.Cleanup(func() {
		takeoverEntryPath, takeoverUserHomeDir, takeoverCallControl = oldEntry, oldHome, oldCall
	})
	called := false
	takeoverEntryPath = func(id string) (string, error) { return entry, nil }
	takeoverUserHomeDir = func() (string, error) { return home, nil }
	takeoverCallControl = func(method string, params map[string]any, output io.Writer) error {
		called = true
		return nil
	}
	t.Setenv("PATH", bin)

	var out, notice bytes.Buffer
	if err := fenTakeoverCommand([]string{"codex", "on", "--dry-run"}, false, &out, &notice); err != nil {
		t.Fatalf("fenTakeoverCommand dry-run failed: %v", err)
	}
	if called {
		t.Fatal("dry-run must not call takeover.set")
	}
	text := out.String()
	for _, want := range []string{entry, launcher.MovedName(entry), entry + ".fennec-original.json", "Dry run: no files were modified."} {
		if !strings.Contains(text, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, text)
		}
	}
	if _, err := os.Lstat(entry + ".fennec-original.json"); !os.IsNotExist(err) {
		t.Fatal("dry-run created backup record")
	}
}

func TestFenTakeoverDryRunJSON(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(bin, "codex")
	if err := os.WriteFile(entry, []byte("#!/bin/sh\necho codex\n"), 0700); err != nil {
		t.Fatal(err)
	}

	oldEntry, oldHome, oldCall := takeoverEntryPath, takeoverUserHomeDir, takeoverCallControl
	t.Cleanup(func() {
		takeoverEntryPath, takeoverUserHomeDir, takeoverCallControl = oldEntry, oldHome, oldCall
	})
	takeoverEntryPath = func(id string) (string, error) { return entry, nil }
	takeoverUserHomeDir = func() (string, error) { return home, nil }
	takeoverCallControl = func(string, map[string]any, io.Writer) error {
		t.Fatal("dry-run must not call control")
		return nil
	}
	t.Setenv("PATH", bin)

	var out bytes.Buffer
	if err := fenTakeoverCommand([]string{"codex", "on", "--dry-run"}, true, &out, io.Discard); err != nil {
		t.Fatalf("fenTakeoverCommand dry-run json failed: %v", err)
	}
	var decoded struct {
		DryRun         bool   `json:"dry_run"`
		Action         string `json:"action"`
		Entry          string `json:"entry"`
		BackupOriginal string `json:"backup_original"`
		BackupRecord   string `json:"backup_record"`
	}
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if !decoded.DryRun || decoded.Action != launcher.EntryActionReplaceRegular || decoded.Entry != entry || decoded.BackupOriginal != launcher.MovedName(entry) || decoded.BackupRecord != entry+".fennec-original.json" {
		t.Fatalf("unexpected dry-run json: %+v", decoded)
	}
}

func TestFenTakeoverOnPrintsPlanBeforeControlCall(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(bin, "codex")
	if err := os.WriteFile(entry, []byte("#!/bin/sh\necho codex\n"), 0700); err != nil {
		t.Fatal(err)
	}

	oldEntry, oldHome, oldCall := takeoverEntryPath, takeoverUserHomeDir, takeoverCallControl
	t.Cleanup(func() {
		takeoverEntryPath, takeoverUserHomeDir, takeoverCallControl = oldEntry, oldHome, oldCall
	})
	var out, notice bytes.Buffer
	sawNoticeBeforeControl := false
	takeoverEntryPath = func(id string) (string, error) { return entry, nil }
	takeoverUserHomeDir = func() (string, error) { return home, nil }
	takeoverCallControl = func(method string, params map[string]any, output io.Writer) error {
		if method != "takeover.set" || params["agent"] != "codex" || params["enabled"] != true {
			t.Fatalf("unexpected control call: %s %+v", method, params)
		}
		sawNoticeBeforeControl = strings.Contains(notice.String(), entry) && strings.Contains(notice.String(), entry+".fennec-original.json")
		_, err := io.WriteString(output, `{"ok":true}`+"\n")
		return err
	}
	t.Setenv("PATH", bin)

	if err := fenTakeoverCommand([]string{"codex", "on"}, false, &out, &notice); err != nil {
		t.Fatalf("fenTakeoverCommand failed: %v", err)
	}
	if !sawNoticeBeforeControl {
		t.Fatalf("expected entry replacement plan on notice before control call, got:\n%s", notice.String())
	}
	if strings.TrimSpace(out.String()) != `{"ok":true}` {
		t.Fatalf("stdout = %q, want JSON response", out.String())
	}
}

func TestFenTakeoverWarnsAndSkipsOutsideHomeSymlink(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	outsideBin := filepath.Join(root, "usr/local/bin")
	otherBin := filepath.Join(root, "other/.local/bin")
	for _, dir := range []string{home, outsideBin, otherBin} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(otherBin, "codex")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho codex\n"), 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(outsideBin, "codex")
	if err := os.Symlink(target, entry); err != nil {
		t.Fatal(err)
	}
	daemon := filepath.Join(root, "fen")
	if err := os.WriteFile(daemon, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("PATH", outsideBin)

	coverage, err := installManagedEntryAt(context.Background(), daemon, "codex")
	if !errors.Is(err, launcher.ErrOutsideHomeSymlink) {
		t.Fatalf("err = %v, want ErrOutsideHomeSymlink", err)
	}
	if coverage != "new_shells" {
		t.Fatalf("coverage = %q, want new_shells", coverage)
	}
	info, lstatErr := os.Lstat(entry)
	if lstatErr != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("outside-home symlink was modified: %v", lstatErr)
	}

	var out bytes.Buffer
	if err := fenTakeoverCommand([]string{"codex", "on", "--dry-run"}, false, &out, io.Discard); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if !strings.Contains(out.String(), "Warning: skipping entry replacement") || !strings.Contains(out.String(), "shims") {
		t.Fatalf("expected outside-home warning in output:\n%s", out.String())
	}
}
