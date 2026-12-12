package launcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlanEntryReplacementRegularFileInHome(t *testing.T) {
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

	plan := PlanEntryReplacement("codex", entry, home, bin)
	if plan.Action != EntryActionReplaceRegular {
		t.Fatalf("action = %q, want %q", plan.Action, EntryActionReplaceRegular)
	}
	if plan.Entry != entry {
		t.Fatalf("entry = %q, want %q", plan.Entry, entry)
	}
	if plan.BackupOriginal != MovedName(entry) {
		t.Fatalf("backup original = %q, want %q", plan.BackupOriginal, MovedName(entry))
	}
	if plan.BackupRecord != entry+".fennec-original.json" {
		t.Fatalf("backup record = %q, want %q", plan.BackupRecord, entry+".fennec-original.json")
	}
}

func TestPlanEntryReplacementSymlinkInHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(home, ".local/bin")
	pkg := filepath.Join(home, ".npm/bin")
	for _, dir := range []string{bin, pkg} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(pkg, "codex")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho codex\n"), 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(bin, "codex")
	if err := os.Symlink(target, entry); err != nil {
		t.Fatal(err)
	}

	plan := PlanEntryReplacement("codex", entry, home, bin)
	if plan.Action != EntryActionReplaceSymlink {
		t.Fatalf("action = %q, want %q", plan.Action, EntryActionReplaceSymlink)
	}
	if plan.BackupOriginal != "" {
		t.Fatalf("backup original = %q, want empty for symlink", plan.BackupOriginal)
	}
	if plan.BackupRecord != entry+".fennec-original.json" {
		t.Fatalf("backup record = %q, want %q", plan.BackupRecord, entry+".fennec-original.json")
	}
}

func TestPlanEntryReplacementSkipsDirectOutsideHomeSymlink(t *testing.T) {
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

	plan := PlanEntryReplacement("codex", entry, home, outsideBin)
	if plan.Action != EntryActionSkipOutsideHome {
		t.Fatalf("action = %q, want %q", plan.Action, EntryActionSkipOutsideHome)
	}
	if plan.OutsideSymlink != entry {
		t.Fatalf("outside symlink = %q, want %q", plan.OutsideSymlink, entry)
	}
	if plan.BackupOriginal != "" || plan.BackupRecord != "" {
		t.Fatalf("expected no backups when skipped, got %+v", plan)
	}
}

func TestPlanEntryReplacementSkipsHomeEntryReferencedByOutsideSymlink(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	homeBin := filepath.Join(home, ".local/bin")
	outsideBin := filepath.Join(root, "usr/local/bin")
	for _, dir := range []string{homeBin, outsideBin} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	entry := filepath.Join(homeBin, "codex")
	if err := os.WriteFile(entry, []byte("#!/bin/sh\necho codex\n"), 0700); err != nil {
		t.Fatal(err)
	}
	outsideLink := filepath.Join(outsideBin, "codex")
	if err := os.Symlink(entry, outsideLink); err != nil {
		t.Fatal(err)
	}

	searchPath := homeBin + string(os.PathListSeparator) + outsideBin
	plan := PlanEntryReplacement("codex", entry, home, searchPath)
	if plan.Action != EntryActionSkipOutsideHome {
		t.Fatalf("action = %q, want %q", plan.Action, EntryActionSkipOutsideHome)
	}
	if plan.OutsideSymlink != outsideLink {
		t.Fatalf("outside symlink = %q, want %q", plan.OutsideSymlink, outsideLink)
	}
}

func TestPlanEntryReplacementAlreadyWrapped(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(bin, "codex")
	daemon := filepath.Join(root, "fen")
	if err := os.WriteFile(entry, []byte("#!/bin/sh\necho codex\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(daemon, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := InstallEntry(entry, daemon, "codex"); err != nil {
		t.Fatal(err)
	}

	plan := PlanEntryReplacement("codex", entry, home, bin)
	if plan.Action != EntryActionAlreadyWrapped {
		t.Fatalf("action = %q, want %q", plan.Action, EntryActionAlreadyWrapped)
	}
	if plan.BackupOriginal != MovedName(entry) {
		t.Fatalf("backup original = %q, want %q", plan.BackupOriginal, MovedName(entry))
	}
	if plan.BackupRecord != entry+".fennec-original.json" {
		t.Fatalf("backup record = %q, want %q", plan.BackupRecord, entry+".fennec-original.json")
	}
}

func TestPlanEntryReplacementNoEntry(t *testing.T) {
	home := t.TempDir()
	plan := PlanEntryReplacement("codex", "", home, "")
	if plan.Action != EntryActionShimsOnly {
		t.Fatalf("action = %q, want %q", plan.Action, EntryActionShimsOnly)
	}
	if plan.ShimPath != filepath.Join(home, ".local/share/fennec/shims/codex") {
		t.Fatalf("shim path = %q", plan.ShimPath)
	}
}
