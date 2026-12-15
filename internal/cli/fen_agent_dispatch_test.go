package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/launcher"
)

type dispatchRecord struct {
	kind, agent string
	args        []string
}

func stubDispatch(t *testing.T, enabled []string, passthrough bool, localErr error) *dispatchRecord {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(launcher.PassthroughEnv, "")
	t.Setenv(launcher.RelayEnv, "")
	t.Setenv(launcher.DispatchedEnv, "")
	if err := launcher.PublishEnabled(filepath.Join(home, ".config/fennec/takeover.json"), enabled); err != nil {
		t.Fatal(err)
	}
	rec := &dispatchRecord{}
	p1, p2, p3, p4 := dispatchShouldPassthrough, dispatchExecPassthrough, dispatchExecLocal, dispatchRunAgent
	t.Cleanup(func() {
		dispatchShouldPassthrough, dispatchExecPassthrough, dispatchExecLocal, dispatchRunAgent = p1, p2, p3, p4
	})
	set := func(kind, agent string, args []string, err error) error {
		*rec = dispatchRecord{kind, agent, append([]string(nil), args...)}
		return err
	}
	dispatchShouldPassthrough = func(string, []string) bool { return passthrough }
	dispatchExecPassthrough = func(agent string, args []string, _ string) error { return set("passthrough", agent, args, nil) }
	dispatchExecLocal = func(agent string, args []string, _ string) error { return set("local", agent, args, localErr) }
	dispatchRunAgent = func(arguments []string) error { return set("cloud", arguments[0], arguments[1:], nil) }
	return rec
}

func TestFenAgentCloudRoutesToRunAgent(t *testing.T) {
	rec := stubDispatch(t, []string{"claude"}, false, nil)
	if err := Run([]string{"fen", "claude", "hello"}, io.Discard); err != nil || !reflect.DeepEqual(*rec, dispatchRecord{"cloud", "claude", []string{"hello"}}) {
		t.Fatalf("got err=%v rec=%+v", err, *rec)
	}
}

func TestFenAgentThisMacRunsExecLocal(t *testing.T) {
	rec := stubDispatch(t, []string{}, false, nil)
	if err := Run([]string{"fen", "claude", "hello"}, io.Discard); err != nil || !reflect.DeepEqual(*rec, dispatchRecord{"local", "claude", []string{"hello"}}) {
		t.Fatalf("got err=%v rec=%+v", err, *rec)
	}
}

func TestFenAgentThisMacNotInstalledReturnsClearError(t *testing.T) {
	rec := stubDispatch(t, []string{}, false, launcher.ErrNotInstalled)
	err := Run([]string{"fen", "claude"}, io.Discard)
	want := "claude is set to run on This Mac, but it is not installed here. Switch it to Cloud in Fennec, or install it on this Mac."
	if err == nil || err.Error() != want || ExitCode(err) == 0 || rec.kind != "local" {
		t.Fatalf("got err=%v (exit %d) rec=%+v, want %q", err, ExitCode(err), *rec, want)
	}
}

func TestFenAgentVersionPassesThroughLocally(t *testing.T) {
	rec := stubDispatch(t, []string{"claude"}, false, nil)
	if err := Run([]string{"fen", "claude", "--version"}, io.Discard); err != nil || !reflect.DeepEqual(*rec, dispatchRecord{"local", "claude", []string{"--version"}}) {
		t.Fatalf("local query got err=%v rec=%+v", err, *rec)
	}
	rec = stubDispatch(t, []string{"claude"}, true, nil)
	if err := Run([]string{"fen", "claude", "--version"}, io.Discard); err != nil || !reflect.DeepEqual(*rec, dispatchRecord{"passthrough", "claude", []string{"--version"}}) {
		t.Fatalf("passthrough got err=%v rec=%+v", err, *rec)
	}
}

func TestFenAgentMixedRunLocations(t *testing.T) {
	rec := stubDispatch(t, []string{"claude"}, false, nil)
	if err := Run([]string{"fen", "claude", "hi"}, io.Discard); err != nil || !reflect.DeepEqual(*rec, dispatchRecord{"cloud", "claude", []string{"hi"}}) {
		t.Fatalf("fen claude got err=%v rec=%+v", err, *rec)
	}
	*rec = dispatchRecord{}
	if err := Run([]string{"fen", "cursor-agent", "hi"}, io.Discard); err != nil || !reflect.DeepEqual(*rec, dispatchRecord{"local", "cursor", []string{"hi"}}) {
		t.Fatalf("fen cursor-agent got err=%v rec=%+v", err, *rec)
	}
}

func TestFenAgentEquivalentToDispatchAgent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		enabled  []string
		args     []string
		localErr error
	}{
		{"cloud", []string{"claude"}, []string{"hi"}, nil},
		{"this_mac", []string{}, []string{"hi"}, nil},
		{"not_installed", []string{}, nil, launcher.ErrNotInstalled},
		{"version", []string{"claude"}, []string{"--version"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recFen := stubDispatch(t, tc.enabled, false, tc.localErr)
			errFen := Run(append([]string{"fen", "claude"}, tc.args...), io.Discard)
			gotFen := *recFen
			recShim := stubDispatch(t, tc.enabled, false, tc.localErr)
			errShim := Run(append([]string{"dispatch-agent", "claude"}, tc.args...), io.Discard)
			if !reflect.DeepEqual(gotFen, *recShim) || (errFen == nil) != (errShim == nil) || (errFen != nil && errFen.Error() != errShim.Error()) {
				t.Fatalf("mismatch: fen=(%+v, %v) dispatch-agent=(%+v, %v)", gotFen, errFen, *recShim, errShim)
			}
		})
	}
}

func TestFenAgentCollisionKeepsAgentLogin(t *testing.T) {
	rec := stubDispatch(t, []string{"cursor"}, false, nil)
	p1, p2, p3 := agentEnsureControl, agentControlSocket, agentControlCall
	t.Cleanup(func() { agentEnsureControl, agentControlSocket, agentControlCall = p1, p2, p3 })
	var called string
	agentEnsureControl = func(context.Context) error { return nil }
	agentControlSocket = func() (string, error) { return "/tmp/test.sock", nil }
	agentControlCall = func(_ context.Context, _, method string, _, _ any) error { called = method; return nil }
	if err := Run([]string{"fen", "agent", "account", "claude"}, io.Discard); err != nil || called != "agent.account.get" || rec.kind != "" {
		t.Fatalf("got err=%v method=%q rec=%+v", err, called, *rec)
	}
}

func TestCloudConsentSwitchBackSendsTakeoverSet(t *testing.T) {
	if os.Getenv("FENNEC_TEST_CONSENT_SWITCH_BACK") == "1" {
		if err := cloudConsentGate(os.Getenv("HOME"), "claude", "", nil); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	home := shortTempDir(t, "fen-consent-")
	binDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte("#!/bin/sh\necho LOCAL_CLAUDE_RAN\n"), 0755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received, ready, done := make(chan json.RawMessage, 1), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- control.Serve(ctx, filepath.Join(home, ".config/fennec/ipc/control.sock"), map[string]control.Handler{
			"daemon.ping": func(context.Context, json.RawMessage) (any, error) { return nil, nil },
			"takeover.set": func(_ context.Context, raw json.RawMessage) (any, error) {
				received <- append(json.RawMessage(nil), raw...)
				return nil, nil
			},
		}, func() { close(ready) })
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("start timeout")
	}
	cmdCtx, cmdCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cmdCancel()
	cmd := exec.CommandContext(cmdCtx, os.Args[0], "-test.run=^TestCloudConsentSwitchBackSendsTakeoverSet$")
	cmd.Env = []string{"FENNEC_TEST_CONSENT_SWITCH_BACK=1", "HOME=" + home, "PATH=" + binDir + ":/usr/bin:/bin", "TERM=dumb", "FENNEC_NO_AUTOSTART=1"}
	cmd.Stdin = strings.NewReader("2\n")
	out, err := cmd.CombinedOutput()
	cancel()
	if serveErr := <-done; serveErr != nil {
		t.Fatal(serveErr)
	}
	if err != nil || !strings.Contains(string(out), "LOCAL_CLAUDE_RAN") {
		t.Fatalf("consent switch-back failed: err=%v out=%q", err, string(out))
	}
	var params struct {
		Agent   string `json:"agent"`
		Enabled *bool  `json:"enabled"`
	}
	select {
	case raw := <-received:
		if err := json.Unmarshal(raw, &params); err != nil || params.Agent != "claude" || params.Enabled == nil || *params.Enabled {
			t.Fatalf("unexpected takeover.set params: %s (err=%v)", string(raw), err)
		}
	default:
		t.Fatal("takeover.set was not called")
	}
}
