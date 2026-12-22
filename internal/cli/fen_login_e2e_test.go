package cli

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/account"
)

func TestDefaultBaseCredentialsFallsBackToIsolatedFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FENNEC_CREDENTIALS_FILE", "")
	creds := defaultBaseCredentials(home, filepath.Join(home, "bin", "fen"))
	fileCreds, ok := creds.(account.FileCredentials)
	if !ok {
		t.Fatalf("expected FileCredentials fallback, got %T", creds)
	}
	want := filepath.Join(home, ".config/fennec/credentials")
	if fileCreds.Path != want {
		t.Fatalf("credentials path = %q, want %q", fileCreds.Path, want)
	}

	custom := filepath.Join(home, "custom.cred")
	t.Setenv("FENNEC_CREDENTIALS_FILE", custom)
	creds = defaultBaseCredentials(home, filepath.Join(home, "bin", "fen"))
	fileCreds, ok = creds.(account.FileCredentials)
	if !ok || fileCreds.Path != custom {
		t.Fatalf("expected custom FileCredentials %q, got %#v", custom, creds)
	}
}

func TestStandaloneFenAutoStartsAndStopsDaemon(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping standalone binary build in short mode")
	}
	home := t.TempDir()
	bin := filepath.Join(t.TempDir(), "fen")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/fen")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fen: %v\n%s", err, out)
	}
	run := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fen %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "daemon", "stop")
		cmd.Env = append(os.Environ(), "HOME="+home)
		_ = cmd.Run()
	})

	// Running fen status in a fresh HOME must auto-start the background daemon
	// without hanging on inherited stdio pipes.
	statusOut := run("status")
	if !strings.Contains(statusOut, `"account"`) {
		t.Fatalf("unexpected fen status output: %s", statusOut)
	}
	projectsOut := run("projects", "--local")
	if strings.TrimSpace(projectsOut) != "[]" {
		t.Fatalf("expected empty local projects list, got: %s", projectsOut)
	}
	run("daemon", "stop")
}

type simpleResponseRecorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func newResponseRecorder() *simpleResponseRecorder {
	return &simpleResponseRecorder{header: make(http.Header), code: 200}
}
func (r *simpleResponseRecorder) Header() http.Header         { return r.header }
func (r *simpleResponseRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *simpleResponseRecorder) WriteHeader(code int)        { r.code = code }
