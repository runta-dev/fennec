package toolpath

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteServerOnlyUsesCanonicalPath(t *testing.T) {
	home := filepath.Join(t.TempDir(), "cloud home")
	bin := filepath.Join(home, ".local/fennec/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "fennec-terminal"), []byte("#!/bin/sh\necho old\n"), 0700); err != nil {
		t.Fatal(err)
	}
	run := func() ([]byte, error) {
		cmd := exec.Command("sh", "-c", "exec "+RemoteServer+" list")
		cmd.Env = []string{"HOME=" + home}
		return cmd.Output()
	}
	if out, err := run(); err == nil || len(out) != 0 {
		t.Fatalf("invoked obsolete CLI: %q, %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(bin, "fennec-server"), []byte("#!/bin/sh\necho \"$1\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err != nil || string(out) != "list\n" {
		t.Fatalf("server invocation: %q, %v", out, err)
	}
}

func TestJoinOrdersFennecThenInheritedThenToolchains(t *testing.T) {
	got := Join("/home/u", "/usr/local/sbin:/usr/bin:/bin")
	want := "/home/u/.local/fennec/node/bin:/home/u/.local/fennec/agents/bin:/home/u/.local/fennec/bin:/home/u/.local/bin:" +
		"/usr/local/sbin:/usr/bin:/bin:/usr/local/go/bin:/home/u/go/bin:/home/u/.cargo/bin"
	if got != want {
		t.Fatalf("Join = %q\nwant   %q", got, want)
	}
}

func TestJoinIsIdempotentAndKeepsExistingPosition(t *testing.T) {
	once := Join("/home/u", "/usr/local/go/bin:/usr/bin")
	if !strings.Contains(once, "/usr/bin:/home/u/go/bin") || strings.Index(once, "/usr/local/go/bin") > strings.Index(once, "/usr/bin") {
		t.Fatalf("existing toolchain directory moved: %q", once)
	}
	if twice := Join("/home/u", once); twice != once {
		t.Fatalf("not idempotent: %q then %q", once, twice)
	}
}

func TestJoinWithEmptyPathAddsNoEmptyEntry(t *testing.T) {
	for _, entry := range strings.Split(Join("/home/u", ""), ":") {
		if entry == "" {
			t.Fatal("empty PATH entry would mean the current directory")
		}
	}
}

// The shell form must resolve to the same directories as Join, in the same order.
func TestShellExportMatchesJoin(t *testing.T) {
	home := "/home/u"
	cmd := exec.Command("sh", "-c", ShellExport+`; printf %s "$PATH"`)
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/local/sbin:/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := Join(home, "/usr/local/sbin:/usr/bin:/bin"); string(out) != want {
		t.Fatalf("shell PATH = %q, want %q", out, want)
	}
	cmd = exec.Command("sh", "-c", `unset PATH; `+ShellExport+`; printf %s "$PATH"`)
	cmd.Env = []string{"HOME=" + home}
	out, err = cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := Join(home, ""); string(out) != want {
		t.Fatalf("shell PATH with no inherited PATH = %q, want %q", out, want)
	}
}

// On a runtime image whose default PATH lacks Go, the export finds go and gofmt.
func TestShellExportFindsGoAndGofmtInUsrLocal(t *testing.T) {
	for _, tool := range []string{"go", "gofmt"} {
		if _, err := os.Stat("/usr/local/go/bin/" + tool); err != nil {
			t.Skip("no Go toolchain at /usr/local/go/bin")
		}
		base := exec.Command("sh", "-c", "command -v "+tool)
		base.Env = []string{"PATH=/usr/bin:/bin"}
		if base.Run() == nil {
			t.Skip(tool + " is already on the default PATH")
		}
	}
	cmd := exec.Command("sh", "-c", ShellExport+`; command -v go && command -v gofmt`)
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go or gofmt not found: %v %s", err, out)
	}
}
