package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/telemetry"
)

func TestInstalledDesktopOwnerTelemetry(t *testing.T) {
	binary, output := os.Getenv("FENNEC_OWNER_QA_DESKTOP"), os.Getenv("FENNEC_OWNER_QA_OUTPUT")
	if runtime.GOOS != "darwin" || binary == "" || output == "" {
		t.Skip("requires the isolated installed guest and a dedicated Desktop build")
	}
	const bridge = "http://127.0.0.1:18746"
	const endpoint = "https://fennec-website-test.runta-inc.workers.dev/api/telemetry"
	const account = "11111111-2222-4333-8444-555555555555"
	home, err := os.MkdirTemp("/tmp", "fen846-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	telemetry.Configure(telemetry.Options{Home: home, Client: "menubar", Version: "0.0.0-dev", URL: endpoint})
	telemetry.SetUser(account)
	defer telemetry.Configure(telemetry.Options{})
	request := func(method, path string, body []byte) (json.RawMessage, error) {
		req, err := http.NewRequestWithContext(ctx, method, bridge+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("QA bridge status %d", response.StatusCode)
		}
		return raw, err
	}
	prefs, _ := json.Marshal(telemetry.Preferences())
	if _, err := request("POST", "/v1/telemetry/preferences", prefs); err != nil {
		t.Fatal(err)
	}
	shown := make(chan json.RawMessage, 1)
	handlers := map[string]control.Handler{
		"board.context": func(context.Context, json.RawMessage) (any, error) { return map[string]string{"scope": "local"}, nil },
		"telemetry.record": func(ctx context.Context, raw json.RawMessage) (any, error) {
			result, err := recordTelemetry(ctx, raw)
			var event struct {
				Event  string
				Fields struct{ Step string }
			}
			_ = json.Unmarshal(raw, &event)
			if event.Event == "client_reply_displayed" && event.Fields.Step == "live" {
				select {
				case shown <- append(json.RawMessage(nil), raw...):
				default:
				}
			}
			return result, err
		},
	}
	for _, method := range []string{"board.call", "board.local.call"} {
		handlers[method] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params struct {
				Method, Path string
				Body         json.RawMessage
			}
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			started := time.Now()
			result, err := request(params.Method, params.Path, params.Body)
			if op := boardOperation(params.Method, params.Path); op != "" {
				recordBoardOperationResult(home, op, params.Path, result, started, err)
			}
			return result, err
		}
	}
	ready := make(chan struct{})
	go func() {
		_ = control.Serve(ctx, filepath.Join(home, ".config/fennec/ipc/control.sock"), handlers, func() { close(ready) })
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := os.MkdirAll(output, 0700); err != nil {
		t.Fatal(err)
	}
	shot := filepath.Join(output, "desktop.png")
	_ = os.Remove(shot)
	command := exec.CommandContext(ctx, binary, "--cloud")
	command.Env = append(os.Environ(), "HOME="+home, "FENNEC_DESKTOP_SHOT="+shot, "FENNEC_DESKTOP_SHOT_BACKGROUND=1", "FENNEC_TELEMETRY_TEST=1", "FENNEC_TEST_MODE=1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = command.Process.Kill(); _ = command.Wait() }()
	time.Sleep(3 * time.Second)
	if err := os.WriteFile(shot+".request", []byte("main:telemetry-qa"), 0600); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(shot); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
	time.Sleep(time.Second)
	if err := os.WriteFile(shot+".request", []byte("measure-interaction:send:Desktop owner telemetry acceptance"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-shown:
		if err := os.WriteFile(filepath.Join(output, "desktop-displayed.json"), event, 0600); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("no live Desktop reply display", ctx.Err())
	}
	_ = os.Remove(shot)
	_ = os.WriteFile(shot+".request", []byte("main:telemetry-qa"), 0600)
	telemetry.Flush(ctx)
	time.Sleep(time.Second)
}
