package terminalstream

import (
	"context"
	"encoding/json"
	cloudruntime "fennec/internal/runtime"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestServeForwardsTermEnvToLaunchAndAttach(t *testing.T) {
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	defer clientR.Close()
	defer clientW.Close()

	wantEnv := map[string]string{
		"TERM":                 "xterm-256color",
		"TERM_PROGRAM":         "Apple_Terminal",
		"TERM_PROGRAM_VERSION": "470.2",
		"COLORTERM":            "",
	}
	var gotLaunch cloudruntime.LocalLaunch
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		defer serverW.Close()
		done <- Serve(ctx, serverR, serverW, func(ctx context.Context, launch cloudruntime.LocalLaunch) (cloudruntime.LocalTerminal, *exec.Cmd, error) {
			gotLaunch = launch
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "printf 'TP=%s CT=%s\\n' \"$TERM_PROGRAM\" \"$COLORTERM\"")
			cmd.Env = []string{"PATH=/usr/bin:/bin", "TERM=dumb", "COLORTERM=truecolor"}
			return cloudruntime.LocalTerminal{ID: launch.ID, Agent: launch.Agent, Address: "t1", State: "live"}, cmd, nil
		})
	}()

	dec := json.NewDecoder(clientR)
	enc := json.NewEncoder(clientW)
	var ready Frame
	if err := dec.Decode(&ready); err != nil || ready.Type != "ready" {
		t.Fatalf("ready frame: %+v err=%v", ready, err)
	}
	id := strings.Repeat("a", 32)
	if err := enc.Encode(Frame{
		Type:    "launch",
		ID:      id,
		Rows:    24,
		Columns: 80,
		Term:    "xterm-256color",
		TermEnv: wantEnv,
		Launch:  &cloudruntime.LocalLaunch{ID: id, Agent: "claude", LocalDirectory: "/", Device: "1234abcd"},
	}); err != nil {
		t.Fatal(err)
	}

	var output strings.Builder
	for {
		var frame Frame
		if err := dec.Decode(&frame); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if frame.Type == "data" {
			output.Write(frame.Data)
		}
		if frame.Type == "exit" {
			break
		}
		if frame.Type == "error" {
			t.Fatalf("unexpected error frame: %+v", frame)
		}
	}
	clientW.Close()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
	if !reflect.DeepEqual(gotLaunch.TerminalEnv, wantEnv) {
		t.Fatalf("launch.TerminalEnv = %#v, want %#v", gotLaunch.TerminalEnv, wantEnv)
	}
	if !strings.Contains(output.String(), "TP=Apple_Terminal CT=") {
		t.Fatalf("attach process did not receive TermEnv; output = %q", output.String())
	}
}
