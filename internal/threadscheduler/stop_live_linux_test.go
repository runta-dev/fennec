package threadscheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	cloudruntime "fennec/internal/runtime"
)

func TestLiveKimiStopProcessTree(t *testing.T) {
	herdr := os.Getenv("FENNEC_STOP_HERDR")
	kimi := os.Getenv("FENNEC_STOP_KIMI")
	if herdr == "" || kimi == "" {
		t.Skip("requires explicit Herdr and Kimi binaries; uses an isolated runtime and board")
	}
	root, err := os.MkdirTemp("", "fen-stop-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	query := func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err != nil {
			return nil, err
		}
		command := exec.CommandContext(ctx, herdr, "connect")
		command.Env = append(os.Environ(), "HC_SESSION=fen-stop", "HC_SOCKET="+filepath.Join(root, "core.sock"), "XDG_STATE_HOME="+root, "XDG_CONFIG_HOME="+root, "HC_TERMINAL_ID=", "FENNEC_PURPOSE=isolated-v1")
		command.Stdin = bytes.NewReader(append(body, '\n'))
		var stderr bytes.Buffer
		command.Stderr = &stderr
		raw, err := command.Output()
		if err != nil {
			return nil, fmt.Errorf("%s: %w: %s", method, err, stderr.String())
		}
		var response struct {
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return nil, err
		}
		if len(response.Error) > 0 && string(response.Error) != "null" {
			return nil, fmt.Errorf("%s: %s", method, response.Error)
		}
		return response.Result, nil
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := query(ctx, "server.stop", map[string]any{}); err != nil {
			t.Errorf("stop isolated runtime: %v", err)
		}
	}()
	for _, action := range []string{board.StopDone, board.StopOnly, board.StopRetry} {
		name := action
		if name == "" {
			name = "stop"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			store := board.Store{Home: t.TempDir(), Role: "cloud"}
			project, err := store.CreateProject(board.Project{Name: "Kimi stop acceptance"})
			if err != nil {
				t.Fatal(err)
			}
			request, err := store.CreateRequestWith(project.ID, "test", "Stop Kimi process tree", "", nil, board.Choice{Agent: "kimi", Location: "cloud"})
			if err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			script := `sleep 600 & echo $! > normal.pid
setsid bash -c 'trap "" HUP TERM; echo $$ > detached.pid; exec sleep 600' &
exec "$1" --auto`
			raw, err := query(ctx, "terminal.run", map[string]any{
				"argv": []string{"bash", "-c", script, "fen-stop", kimi}, "cwd": cwd,
				"no_parent": true, "no_notify": true,
				"env":    map[string]string{"KIMI_CODE_NO_AUTO_UPDATE": "1", "KIMI_CODE_TRUST_WORKSPACE": "1"},
				"labels": map[string]string{"fennec.session": request.Session, "fennec.project": project.ID, "fennec.request": strconv.Itoa(request.Number), "fennec.agent": "kimi"},
			})
			if err != nil {
				t.Fatal(err)
			}
			var terminal struct {
				Address string `json:"address"`
				PID     int    `json:"pid"`
				State   string `json:"state"`
			}
			if err := json.Unmarshal(raw, &terminal); err != nil || terminal.Address == "" {
				t.Fatalf("launch: %s: %v", raw, err)
			}
			defer func() {
				cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
				defer stop()
				_, _ = query(cleanup, "terminal.kill", map[string]any{"terminal": terminal.Address})
			}()
			var pids []int
			for ctx.Err() == nil {
				raw, err = query(ctx, "terminal.get", map[string]any{"terminal": terminal.Address})
				if err != nil || json.Unmarshal(raw, &terminal) != nil || terminal.State != "live" {
					t.Fatalf("Kimi startup: %s: %v", raw, err)
				}
				comm, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", terminal.PID))
				normal, _ := os.ReadFile(filepath.Join(cwd, "normal.pid"))
				detached, _ := os.ReadFile(filepath.Join(cwd, "detached.pid"))
				normalPID, _ := strconv.Atoi(strings.TrimSpace(string(normal)))
				detachedPID, _ := strconv.Atoi(strings.TrimSpace(string(detached)))
				if strings.TrimSpace(string(comm)) == "kimi-code" && normalPID > 0 && detachedPID > 0 {
					pids = []int{terminal.PID, normalPID, detachedPID}
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if len(pids) != 3 {
				t.Fatal("Kimi and both children did not become ready", ctx.Err())
			}
			environment, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", terminal.PID))
			if err != nil {
				t.Fatal(err)
			}
			var scope []byte
			for _, entry := range bytes.Split(environment, []byte{0}) {
				if bytes.HasPrefix(entry, []byte("HC_SCOPE=")) && len(entry) > len("HC_SCOPE=") {
					scope = append(append([]byte{0}, entry...), 0)
				}
			}
			if len(scope) == 0 {
				t.Fatal("Kimi has no process ownership scope")
			}
			for _, pid := range pids {
				if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err != nil {
					t.Fatalf("process %d was not alive before stop: %v", pid, err)
				}
			}
			t.Logf("before: terminal=%s state=%s kimi/normal/detached PIDs=%v", terminal.Address, terminal.State, pids)
			if _, err := store.Reconcile(project.ID, request.Number, request.Session, "live"); err != nil {
				t.Fatal(err)
			}
			if action == board.StopDone {
				response := httptest.NewRecorder()
				store.Handler().ServeHTTP(response, httptest.NewRequest("POST", fmt.Sprintf("http://board.fennec/v1/projects/%s/requests/%d/actions", project.ID, request.Number), strings.NewReader(`{"action":"done"}`)))
				if response.Code != 200 {
					t.Fatalf("mark done: %d %s", response.Code, response.Body.String())
				}
			} else if _, err := store.Stop(project.ID, request.Number, "test", action); err != nil {
				t.Fatal(err)
			}
			executor := CloudExecutor{Runtime: &cloudruntime.LocalRuntime{Query: query}, Store: store}
			scheduler := Scheduler{Store: store, Executor: executor, OnError: func(err error) { t.Error(err) }}
			listed, err := executor.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			scheduler.reclaim(ctx, listed)
			raw, err = query(ctx, "terminal.get", map[string]any{"terminal": terminal.Address})
			if err != nil || json.Unmarshal(raw, &terminal) != nil || terminal.State != "finished" {
				t.Fatalf("terminal did not finish: %s: %v", raw, err)
			}
			for _, pid := range pids {
				for ctx.Err() == nil {
					if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); os.IsNotExist(err) {
						break
					}
					time.Sleep(25 * time.Millisecond)
				}
				if ctx.Err() != nil {
					t.Fatalf("process %d survived %s", pid, name)
				}
			}
			processes, err := filepath.Glob("/proc/[0-9]*/environ")
			if err != nil {
				t.Fatal(err)
			}
			for _, process := range processes {
				environment, err := os.ReadFile(process)
				if err == nil && bytes.Contains(append([]byte{0}, environment...), scope) {
					t.Errorf("owned process survived %s: %s", name, filepath.Dir(process))
				}
			}
			got, err := store.Request(project.ID, request.Number)
			if err != nil || got.Stop != nil || got.Reclaim {
				t.Fatalf("stop not reconciled: %+v: %v", got, err)
			}
			if action == board.StopDone && got.Status != board.Resolved || action == board.StopOnly && got.Status != board.NeedsYou || action == board.StopRetry && (got.Status != board.Working || got.Session == request.Session || len(got.Runs) != 2) {
				t.Fatalf("wrong state after %s: %+v", name, got)
			}
			t.Logf("after: terminal=%s state=%s all PIDs absent; request=%s stop cleared", terminal.Address, terminal.State, got.Status)
		})
	}
}
