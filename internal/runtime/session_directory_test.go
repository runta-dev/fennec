package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Match the whole note to catch new prose, prompt fragments or private
// fields. There must be no second agent-specific instructions file.
func checkDeviceNote(t *testing.T, cwd, details string) {
	t.Helper()
	entries, err := os.ReadDir(cwd)
	if err != nil || len(entries) != 1 || entries[0].Name() != "AGENTS.md" {
		t.Fatalf("unexpected session files %v (%v)", entries, err)
	}
	info, err := entries[0].Info()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("unexpected AGENTS.md permissions %v (%v)", info, err)
	}
	want := fmt.Sprintf("# Fennec devices\n\n- Cloud directory `%s`\n", cwd) + details +
		"- Current configuration via `fennec-server context`\n" +
		"- `fennec-server run [--platform linux|macos|any] -- <command>` selects an available host and syncs source when using a worker.\n"
	if data, err := os.ReadFile(filepath.Join(cwd, "AGENTS.md")); err != nil || string(data) != want {
		t.Fatalf("AGENTS.md = %q (%v), want %q", data, err, want)
	}
}

func TestSessionDeviceNoteShowsOnlyConfiguredLocations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FENNEC_MAC_DEVICE", "aaaabbbb")
	t.Setenv("FENNEC_SESSION_DIR", "/unrelated")
	writeFixture(t, filepath.Join(home, ".ssh/fennec/aaaabbbb.conf"), "Host other-mac fennec-device-aaaabbbb\n", time.Time{})
	writeFixture(t, filepath.Join(home, ".ssh/fennec/1234abcd.conf"), "Host desk-mac fennec-device-1234abcd\n  HostName private\n", time.Time{})
	writeFixture(t, filepath.Join(home, ".config/fennec/tailnet-computers.json"), `[{"alias":"linux","host":"private"},{"alias":"builder","primary":true,"check_url":"private"}]`, time.Time{})
	writeFixture(t, filepath.Join(home, ".config/fennec/tailnet-this-mac.json"), `{"work":true}`, time.Time{})
	req := LocalLaunch{ID: "green-hill", Agent: "codex", Device: "1234abcd", LocalDirectory: "/Users/me/My Project", Arguments: []string{literalPrompt}}
	cwd, err := prepareSessionDirectory(home, req)
	if err != nil {
		t.Fatal(err)
	}
	const details = "- Local Mac SSH alias `desk-mac` (also a worker)\n" +
		"- Mac starting directory `/Users/me/My Project`\n" +
		"- Worker SSH aliases `linux`, `builder` (primary)\n"
	checkDeviceNote(t, cwd, details)
	filter := &chatgptPathFilter{home: home, device: req.Device, paths: map[string]string{}}
	cloud, err := filter.sessionDirectory(req.LocalDirectory)
	if err != nil {
		t.Fatal(err)
	}
	checkDeviceNote(t, cloud, details)
	if err := os.Remove(filepath.Join(cloud, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if again, err := filter.sessionDirectory(req.LocalDirectory); err != nil || again != cloud {
		t.Fatalf("reopen %q: %v", again, err)
	}
	if _, err := os.Lstat(filepath.Join(cloud, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("recreated a deleted note: %v", err)
	}
}

func TestSessionDeviceNoteKeepsPathsInOneCodeSpan(t *testing.T) {
	home := t.TempDir()
	req := LocalLaunch{ID: "green-hill", Agent: "codex", LocalDirectory: "/Users/me/\"project\" `a`/dir``"}
	cwd, err := prepareSessionDirectory(home, req)
	if err != nil {
		t.Fatal(err)
	}
	checkDeviceNote(t, cwd, "- Mac starting directory ``` /Users/me/\"project\" `a`/dir`` ```\n")
	if got := deviceNoteCode("/home/a\r\n- extra line"); got != "`/home/a\\r\\n- extra line`" {
		t.Fatalf("path split the device note: %q", got)
	}
}

func TestSessionDirectoryBelongsToUser(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "agy"} {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			request := LocalLaunch{ID: "sunny-spicy", Agent: agent, Device: "1234abcd", LocalDirectory: "/"}
			cwd, err := prepareSessionDirectory(home, request)
			if err != nil {
				t.Fatal(err)
			}
			if cwd != filepath.Join(home, ".fen", request.ID) {
				t.Fatal(cwd)
			}
			checkDeviceNote(t, cwd, "")
			for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
				path := filepath.Join(cwd, name)
				if err := os.WriteFile(path, []byte("personal instructions"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := prepareSessionDirectory(home, request); err != nil {
					t.Fatal(err)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "personal instructions" {
					t.Fatalf("changed %s", name)
				}
			}
		})
	}
}

func TestSessionDeviceNoteSkipsExistingDirectoriesLoginAndResume(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".fen", "old-place"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, req := range []LocalLaunch{
		{ID: "old-place", Agent: "codex"},
		{ID: "login-only", Agent: "claude", NativeLogin: true},
		{ID: "resume-only", Agent: "codex", ResumeFrom: "old-place"},
	} {
		cwd, err := prepareSessionDirectory(home, req)
		if err != nil {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir(cwd); err != nil || len(entries) != 0 {
			t.Fatalf("unexpected files in %s: %v (%v)", req.ID, entries, err)
		}
	}
}

func TestSessionDirectoryRejectsSymlink(t *testing.T) {
	home := t.TempDir()
	os.Mkdir(filepath.Join(home, ".fen"), 0700)
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(home, ".fen/sunny-spicy"))
	_, err := prepareSessionDirectory(home, LocalLaunch{ID: "sunny-spicy", Agent: "codex", Device: "1234abcd", LocalDirectory: "/local"})
	if err == nil {
		t.Fatal("session directory symlink accepted")
	}
	if _, err := os.Stat(filepath.Join(outside, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("wrote outside session directory")
	}
}
