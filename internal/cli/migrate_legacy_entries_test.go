package cli

import (
	"bytes"
	"encoding/json"
	"fennec/internal/agentcmd"
	"fennec/internal/launcher"
	"os"
	"path/filepath"
	"testing"
)

func writeLegacyWrapperFixture(t *testing.T, entry string, record agentcmd.EntryRecord) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry+".fennec-original.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte(record.Wrapper), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateLegacyEntriesRestoresSymlink(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "native-codex")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho native\n"), 0755); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(bin, "codex")
	wrapper := "#!/bin/sh\n# Fennec managed entry v1\nexec '/Applications/Fennec.app/Contents/MacOS/fen' dispatch-entry 'codex' '" + target + "' \"$@\"\n"
	writeLegacyWrapperFixture(t, entry, agentcmd.EntryRecord{
		Link:    target,
		Target:  target,
		Wrapper: wrapper,
	})

	if err := migrateLegacyEntries(home, []string{entry}); err != nil {
		t.Fatalf("migrateLegacyEntries: %v", err)
	}
	link, err := os.Readlink(entry)
	if err != nil || link != target {
		t.Fatalf("restored symlink = %q (err=%v), want %q", link, err, target)
	}
	for _, gone := range []string{entry + ".fennec-original.json", entry + ".fennec-lock", legacyEntriesDiagnosticPath(home)} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s still present: %v", gone, err)
		}
	}
}

func TestMigrateLegacyEntriesRestoresRegularFile(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(bin, "kimi")
	moved := launcher.MovedName(entry)
	originalContent := []byte("\x7fELF native kimi binary")
	if err := os.WriteFile(moved, originalContent, 0751); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(moved, 0751); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(moved)
	if err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\n# Fennec managed entry v1\nexec '/Applications/Fennec.app/Contents/MacOS/fen' dispatch-entry 'kimi' '" + moved + "' \"$@\"\n"
	writeLegacyWrapperFixture(t, entry, agentcmd.EntryRecord{
		Target:  moved,
		Wrapper: wrapper,
		Moved:   true,
	})

	if err := migrateLegacyEntries(home, []string{entry}); err != nil {
		t.Fatalf("migrateLegacyEntries: %v", err)
	}
	afterInfo, err := os.Lstat(entry)
	if err != nil {
		t.Fatalf("stat restored entry: %v", err)
	}
	if !afterInfo.Mode().IsRegular() || afterInfo.Mode().Perm() != beforeInfo.Mode().Perm() || !os.SameFile(beforeInfo, afterInfo) {
		t.Fatalf("restored mode/inode mismatch: got %v, want %v", afterInfo.Mode(), beforeInfo.Mode())
	}
	gotContent, err := os.ReadFile(entry)
	if err != nil || !bytes.Equal(gotContent, originalContent) {
		t.Fatalf("restored content = %q (err=%v), want %q", gotContent, err, originalContent)
	}
	for _, gone := range []string{moved, entry + ".fennec-original.json", entry + ".fennec-lock", legacyEntriesDiagnosticPath(home)} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s still present: %v", gone, err)
		}
	}
}

func TestMigrateLegacyEntriesRecordsModifiedWrapperAndIsIdempotent(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "native-codex")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho native\n"), 0755); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(bin, "codex")
	wrapper := "#!/bin/sh\n# Fennec managed entry v1\nexec '/Applications/Fennec.app/Contents/MacOS/fen' dispatch-entry 'codex' '" + target + "' \"$@\"\n"
	writeLegacyWrapperFixture(t, entry, agentcmd.EntryRecord{
		Link:    target,
		Target:  target,
		Wrapper: wrapper,
	})
	modified := wrapper + "# user customization\n"
	if err := os.WriteFile(entry, []byte(modified), 0755); err != nil {
		t.Fatal(err)
	}

	if err := migrateLegacyEntries(home, []string{entry}); err != nil {
		t.Fatalf("first migrateLegacyEntries: %v", err)
	}
	data, err := os.ReadFile(entry)
	if err != nil || string(data) != modified {
		t.Fatalf("modified wrapper changed: %q (err=%v)", data, err)
	}
	if _, err := os.Lstat(entry + ".fennec-original.json"); err != nil {
		t.Fatalf("sidecar removed despite modification: %v", err)
	}
	diagPath := legacyEntriesDiagnosticPath(home)
	raw, err := os.ReadFile(diagPath)
	if err != nil {
		t.Fatalf("read legacy-entries.json: %v", err)
	}
	var diag struct {
		Failed map[string]string `json:"failed"`
	}
	if err := json.Unmarshal(raw, &diag); err != nil {
		t.Fatalf("unmarshal legacy-entries.json: %v", err)
	}
	if diag.Failed[entry] == "" {
		t.Fatalf("expected failure for %s in legacy-entries.json, got %+v", entry, diag.Failed)
	}

	// Second run is idempotent.
	if err := migrateLegacyEntries(home, []string{entry}); err != nil {
		t.Fatalf("second migrateLegacyEntries: %v", err)
	}
	raw2, err := os.ReadFile(diagPath)
	if err != nil || !bytes.Equal(raw2, raw) {
		t.Fatalf("second run changed legacy-entries.json: %q vs %q (err=%v)", raw2, raw, err)
	}
	data2, err := os.ReadFile(entry)
	if err != nil || string(data2) != modified {
		t.Fatalf("second run changed modified wrapper: %q (err=%v)", data2, err)
	}

	// Once no failures remain, the diagnostic file is removed and a repeat run is a no-op.
	if err := migrateLegacyEntries(home, nil); err != nil {
		t.Fatalf("clean migrateLegacyEntries: %v", err)
	}
	if _, err := os.Lstat(diagPath); !os.IsNotExist(err) {
		t.Fatalf("legacy-entries.json still present after clean run: %v", err)
	}
	if err := migrateLegacyEntries(home, nil); err != nil {
		t.Fatalf("idempotent empty migrateLegacyEntries: %v", err)
	}
}
