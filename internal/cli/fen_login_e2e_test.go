package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/account"
	"fennec/internal/board"
	"fennec/internal/control"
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

func TestFenLoginWaitAndBoardListingNeverPrintTokens(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	socket := filepath.Join(home, ".config/fennec/ipc/control.sock")

	store := board.Store{Home: home, Role: "local", Namespace: "test"}
	project, err := store.CreateProject(board.Project{Name: "Grok Bot Demo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRequest(project.ID, "agent", "Verify fen CLI login", "End-to-end test body"); err != nil {
		t.Fatal(err)
	}

	var statusCalls atomic.Int32
	var boardCalls atomic.Int32
	handlers := map[string]control.Handler{
		"daemon.ping": func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"pid": os.Getpid(), "build_id": "test-build", "executable": os.Args[0]}, nil
		},
		"account.login": func(context.Context, json.RawMessage) (any, error) {
			return account.Snapshot{
				Status:    "authorizing",
				UserCode:  "GROK-1234",
				URL:       "https://dashboard.runta.com/device?code=GROK-1234",
				ExpiresAt: time.Now().Add(10 * time.Minute),
			}, nil
		},
		"account.status": func(context.Context, json.RawMessage) (any, error) {
			if statusCalls.Add(1) >= 2 {
				return account.Snapshot{Status: "authorized"}, nil
			}
			return account.Snapshot{
				Status:   "authorizing",
				UserCode: "GROK-1234",
				URL:      "https://dashboard.runta.com/device?code=GROK-1234",
			}, nil
		},
		"board.call": func(_ context.Context, raw json.RawMessage) (any, error) {
			if boardCalls.Add(1) == 1 {
				return nil, &control.Fault{Code: "not_ready", Message: "Connecting to the cloud computer", Retryable: true}
			}
			var params struct {
				Method string `json:"method"`
				Path   string `json:"path"`
			}
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			req, err := http.NewRequest(params.Method, "http://board.fennec"+params.Path, nil)
			if err != nil {
				return nil, err
			}
			rec := newResponseRecorder()
			store.Handler().ServeHTTP(rec, req)
			return json.RawMessage(rec.body.Bytes()), nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- control.Serve(ctx, socket, handlers, func() { close(ready) })
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("mock control server did not become ready")
	}
	defer func() {
		cancel()
		<-done
	}()

	var loginOut bytes.Buffer
	if err := fenLoginCommand([]string{"--wait", "--timeout", "10s"}, &loginOut); err != nil {
		t.Fatalf("fen login --wait failed: %v\noutput: %s", err, loginOut.String())
	}
	lines := strings.Split(strings.TrimSpace(loginOut.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON lines (authorizing + authorized), got %d: %s", len(lines), loginOut.String())
	}
	if !strings.Contains(lines[0], "https://dashboard.runta.com/device?code=GROK-1234") || !strings.Contains(lines[1], `"status":"authorized"`) {
		t.Fatalf("unexpected login output: %s", loginOut.String())
	}
	if strings.Contains(strings.ToLower(loginOut.String()), "access_token") {
		t.Fatalf("login output must never include tokens: %s", loginOut.String())
	}

	var projectsOut bytes.Buffer
	if err := fenProjectsCommand(nil, &projectsOut); err != nil {
		t.Fatalf("fen projects failed: %v", err)
	}
	if !strings.Contains(projectsOut.String(), project.ID) || !strings.Contains(projectsOut.String(), "Grok Bot Demo") {
		t.Fatalf("unexpected projects output: %s", projectsOut.String())
	}

	var threadsOut bytes.Buffer
	if err := fenThreadsCommand([]string{project.ID}, &threadsOut); err != nil {
		t.Fatalf("fen threads failed: %v", err)
	}
	if !strings.Contains(threadsOut.String(), "Verify fen CLI login") {
		t.Fatalf("unexpected threads output: %s", threadsOut.String())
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
