package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fennec/internal/launcher"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestDispatchHelperProcess is invoked as a subprocess to act as the real `fen`
// binary for end-to-end passthrough and interactive-TTY tests without needing a
// separate `go build` step.
func TestDispatchHelperProcess(t *testing.T) {
	if os.Getenv("FENNEC_TEST_DISPATCH_HELPER") != "1" {
		return
	}
	idx := -1
	for i, arg := range os.Args {
		if arg == "--" {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(os.Args) {
		os.Exit(2)
	}
	// Intercept brokerReadiness so interactive TTY tests can prove execution
	// entered Fennec's cloud takeover path without needing a live daemon.
	prevReadiness := brokerReadiness
	brokerReadiness = func(context.Context, string) error {
		fmt.Println("FENNEC_CLOUD_TAKEOVER")
		return errTestCloudTakeover
	}
	defer func() { brokerReadiness = prevReadiness }()

	err := Run(os.Args[idx+1:], os.Stdout)
	if errors.Is(err, errTestCloudTakeover) {
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

var errTestCloudTakeover = errors.New("test cloud takeover")

// writeTestFenWrapper creates an executable script that re-execs this test
// binary in helper mode, so shims, entry wrappers, and dispatch-stable run the
// real cli.Run dispatch code.
func writeTestFenWrapper(t *testing.T, path string) {
	t.Helper()
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nFENNEC_TEST_DISPATCH_HELPER=1 exec '%s' -test.run=^TestDispatchHelperProcess$ -- \"$@\"\n", strings.ReplaceAll(testBin, "'", "'\"'\"'"))
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
}

// writeFakeCodexAppServer creates a fake codex binary that speaks line-delimited
// JSON-RPC on stdin/stdout when invoked with app-server, echoing back id, argv,
// and a caller env var, and exiting with a configurable exit code.
func writeFakeCodexAppServer(t *testing.T, path string) {
	t.Helper()
	script := `#!/bin/sh
if [ "$1" = "EXIT_TEST" ]; then
  printf 'EXIT_ARG:%s ENV:%s\n' "$2" "${ORCA_TRACE_ID-}"
  exit 42
fi
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":1,"result":{"server":"fake-codex","args":"%s","trace":"%s"}}\n' "$*" "${ORCA_TRACE_ID-}"
      ;;
    *'"method":"skills/extraRoots/set"'*)
      printf '{"jsonrpc":"2.0","id":2,"result":{"ok":true}}\n'
      ;;
    *)
      printf '{"jsonrpc":"2.0","id":null,"error":{"code":-32601,"message":"unknown"}}\n'
      ;;
  esac
done
`
	if err := os.WriteFile(path, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestCodexAppServerJSONRPCPassthroughAllLayers(t *testing.T) {
	home := t.TempDir()
	// Enable codex takeover in takeover.json so Fennec WOULD intercept if passthrough failed.
	if err := launcher.PublishEnabled(filepath.Join(home, ".config/fennec/takeover.json"), []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	// Also pre-grant consent so interactive/cloud path would not block.
	binDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	realCodex := filepath.Join(binDir, "codex-real")
	writeFakeCodexAppServer(t, realCodex)

	codexLink := filepath.Join(binDir, "codex")
	if err := os.Symlink(realCodex, codexLink); err != nil {
		t.Fatal(err)
	}

	fenBin := filepath.Join(home, "fen")
	writeTestFenWrapper(t, fenBin)

	// Layer 1: PATH shim
	shimsDir := filepath.Join(home, ".local/share/fennec/shims")
	if err := launcher.InstallShims(shimsDir, fenBin, binDir); err != nil {
		t.Fatal(err)
	}

	// Layer 2: Entry wrapper replacing bin/codex
	if err := launcher.InstallEntry(codexLink, fenBin, "codex"); err != nil {
		t.Fatal(err)
	}

	layers := []struct {
		name string
		cmd  func() *exec.Cmd
		args string
	}{
		{
			name: "path-shim",
			cmd: func() *exec.Cmd {
				return exec.Command(filepath.Join(shimsDir, "codex"), "app-server", "--listen", "stdio://")
			},
			args: "app-server --listen stdio://",
		},
		{
			name: "entry-wrapper",
			cmd: func() *exec.Cmd {
				return exec.Command(codexLink, "-c", "model=o3", "app-server")
			},
			args: "-c model=o3 app-server",
		},
		{
			name: "dispatch-stable",
			cmd: func() *exec.Cmd {
				return exec.Command(fenBin, "dispatch-stable", "codex", "app-server")
			},
			args: "app-server",
		},
	}

	rpcInput := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"client\":\"orca\"}}\n" +
		"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"skills/extraRoots/set\",\"params\":{}}\n"

	for _, layer := range layers {
		t.Run(layer.name, func(t *testing.T) {
			cmd := layer.cmd()
			cmd.Env = []string{
				"HOME=" + home,
				"PATH=" + shimsDir + ":" + binDir + ":/usr/bin:/bin",
				"ORCA_TRACE_ID=orca-1222",
			}
			cmd.Stdin = strings.NewReader(rpcInput)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("%s failed: %v\nstdout=%q\nstderr=%q", layer.name, err, stdout.String(), stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("%s wrote unexpected stderr: %q", layer.name, stderr.String())
			}
			want := fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"server\":\"fake-codex\",\"args\":\"%s\",\"trace\":\"orca-1222\"}}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"ok\":true}}\n", layer.args)
			if stdout.String() != want {
				t.Fatalf("%s stdout mismatch:\ngot:  %q\nwant: %q", layer.name, stdout.String(), want)
			}
			if strings.Contains(stdout.String(), "Session detached") || strings.Contains(stderr.String(), "Session detached") {
				t.Fatalf("%s leaked detach notice", layer.name)
			}
		})
	}

	// Verify non-zero exit code and env are preserved byte-for-byte on non-TTY passthrough.
	cmd := exec.Command(filepath.Join(shimsDir, "codex"), "EXIT_TEST", "payload")
	cmd.Env = []string{
		"HOME=" + home,
		"PATH=" + shimsDir + ":" + binDir + ":/usr/bin:/bin",
		"ORCA_TRACE_ID=exit-check",
	}
	out, err := cmd.CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 42 || string(out) != "EXIT_ARG:payload ENV:exit-check\n" {
		t.Fatalf("exit status or output mismatch: out=%q err=%v", out, err)
	}
}

func TestInteractiveTTYRoutesToFennecWhilePassthroughStaysLocal(t *testing.T) {
	shellPath, err := exec.LookPath("bash")
	if err != nil {
		shellPath, err = exec.LookPath("zsh")
		if err != nil {
			t.Skip("neither bash nor zsh installed")
		}
	}

	home := t.TempDir()
	if err := launcher.PublishEnabled(filepath.Join(home, ".config/fennec/takeover.json"), []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	// Pre-record cloud consent for codex so runAgent reaches brokerReadiness immediately.
	if err := recordCloudConsent(home, "codex"); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	realCodex := filepath.Join(binDir, "codex-real")
	if err := os.WriteFile(realCodex, []byte("#!/bin/sh\necho LOCAL_CODEX_RAN \"$@\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	codexLink := filepath.Join(binDir, "codex")
	if err := os.Symlink(realCodex, codexLink); err != nil {
		t.Fatal(err)
	}

	fenBin := filepath.Join(home, "fen")
	writeTestFenWrapper(t, fenBin)

	shimsDir := filepath.Join(home, ".local/share/fennec/shims")
	if err := launcher.InstallShims(shimsDir, fenBin, binDir); err != nil {
		t.Fatal(err)
	}
	if err := launcher.InstallEntry(codexLink, fenBin, "codex"); err != nil {
		t.Fatal(err)
	}

	runInPTY := func(command string, extraEnv ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		// Trailing `; true` prevents bash/zsh from tail-execing the command and
		// replacing itself, so the shell stays the parent process just like at
		// an interactive prompt.
		cmd := exec.CommandContext(ctx, shellPath, "-i", "-c", command+"; true")
		cmd.Env = append([]string{
			"HOME=" + home,
			"PATH=" + shimsDir + ":" + binDir + ":/usr/bin:/bin",
			"TERM=xterm-256color",
		}, extraEnv...)
		ptmx, err := pty.Start(cmd)
		if err != nil {
			t.Fatal(err)
		}
		defer ptmx.Close()

		var out bytes.Buffer
		done := make(chan struct{})
		go func() {
			defer close(done)
			reader := bufio.NewReader(ptmx)
			_, _ = io.Copy(&out, reader)
		}()

		_ = cmd.Wait()
		_ = ptmx.Close()
		<-done
		return out.String()
	}

	// 1. Interactive TTY from interactive shell via PATH shim -> Fennec takeover.
	out := runInPTY("codex")
	if !strings.Contains(out, "FENNEC_CLOUD_TAKEOVER") || strings.Contains(out, "LOCAL_CODEX_RAN") {
		t.Fatalf("interactive TTY shim did not route to Fennec: %q", out)
	}

	// 2. Interactive TTY from interactive shell via entry wrapper -> Fennec takeover.
	out = runInPTY(codexLink)
	if !strings.Contains(out, "FENNEC_CLOUD_TAKEOVER") || strings.Contains(out, "LOCAL_CODEX_RAN") {
		t.Fatalf("interactive TTY entry wrapper did not route to Fennec: %q", out)
	}

	// 3. Even inside an interactive TTY, `codex app-server` passes through locally.
	out = runInPTY("codex app-server")
	if !strings.Contains(out, "LOCAL_CODEX_RAN app-server") || strings.Contains(out, "FENNEC_CLOUD_TAKEOVER") {
		t.Fatalf("codex app-server inside TTY did not pass through: %q", out)
	}

	// 4. Even inside an interactive TTY, FENNEC_PASSTHROUGH=1 passes through locally.
	out = runInPTY("codex", launcher.PassthroughEnv+"=1")
	if !strings.Contains(out, "LOCAL_CODEX_RAN") || strings.Contains(out, "FENNEC_CLOUD_TAKEOVER") {
		t.Fatalf("FENNEC_PASSTHROUGH=1 inside TTY did not pass through: %q", out)
	}
}
