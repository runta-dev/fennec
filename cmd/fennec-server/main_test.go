package main

import (
	"bytes"
	"context"
	"fennec/internal/hookbridge"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"fennec/internal/terminalstream"
	"strconv"
	"testing"
)

// Resident startup launches the same executable's standalone traffic helper.
// Dispatch that real entrypoint when this test binary is used as the service.
func TestMain(m *testing.M) {
	// The resident's entrypoints run below as subprocesses, some through a
	// link named fennec-server; keep their CPU groups off the host.
	if os.Getenv("FENNEC_CPU_GROUP_ROOT") == "" {
		os.Setenv("FENNEC_CPU_GROUP_ROOT", filepath.Join(os.TempDir(), "fennec-server-test-cpu"))
	}
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "agent", "run", "traffic-broker", "receive-project", "workload-exec", "sftp-stdio", "session-download":
			main()
			return
		}
	}
	os.Exit(m.Run())
}

func TestRunCommandHelpAndUsage(t *testing.T) {
	home := t.TempDir()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--help"}, {"-h"}, {}, {"--platform", "linux", "--"}, {"--unknown"}} {
		cmd := exec.CommandContext(t.Context(), binary, append([]string{"run"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			if err != nil || stderr.Len() != 0 {
				t.Fatalf("run %v: %v, %s", args, err, stderr.String())
			}
			for _, want := range []string{"fennec-server run [flags] -- <command>", "worker", "syncs", "--platform macos --", "-wait"} {
				if !strings.Contains(stdout.String(), want) {
					t.Fatalf("run %v is missing %q in %q", args, want, stdout.String())
				}
			}
		} else if err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), "fennec-server run [flags] -- <command>") {
			t.Fatalf("run %v: %v, stdout %q, stderr %q", args, err, stdout.String(), stderr.String())
		}
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("help or invalid arguments started a job: %v, %v", entries, err)
	}
}

func TestProtocolGateRejectsBeforeReadingLaunch(t *testing.T) {
	for _, args := range [][]string{{"serve", "--protocol=0"}, {"serve", "--protocol=999"}, {"serve", "--protocol="}, {"serve", "--protocol=6", "extra"}} {
		if serving, err := serveMode(args); err == nil || serving {
			t.Fatal("incompatible protocol accepted", args)
		}
	}
	if serving, err := serveMode([]string{"serve", "--protocol=" + strconv.Itoa(terminalstream.ProtocolVersion)}); err != nil || !serving {
		t.Fatal(serving, err)
	}
}

func TestCmuxHookCommandChild(t *testing.T) {
	if os.Getenv("FENNEC_CMUX_HOOK_COMMAND_CHILD") != "1" {
		return
	}
	os.Args = []string{"fennec-server", "hook", "petite-neat", strings.Repeat("a", 64)}
	code, err := run()
	if err != nil {
		os.Exit(99)
	}
	os.Exit(code)
}
func TestCmuxHookCommandReturnsDecisionAndHandlesOfflineMac(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "fn-cmux-command-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := hookbridge.SaveBindings(home, "petite-neat", []hookbridge.Binding{{ID: strings.Repeat("a", 64), Name: "Fixture", Event: "Stop", Policy: hookbridge.Observer, TimeoutMS: 1000}}); err != nil {
		t.Fatal(err)
	}
	closeListener, err := hookbridge.Listen(ctx, home, "petite-neat", func(context.Context, hookbridge.Binding, []byte) hookbridge.Result {
		return hookbridge.Result{Code: 2, Stdout: []byte(`{"decision":"block","reason":"fixture"}`), Status: "executed"}
	})
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	invoke := func() ([]byte, error) {
		command := exec.CommandContext(ctx, binary, "-test.run=^TestCmuxHookCommandChild$")
		command.Env = append(os.Environ(), "HOME="+home, "FENNEC_CMUX_HOOK_COMMAND_CHILD=1")
		command.Stdin = strings.NewReader(`{"session_id":"fixture"}`)
		return command.Output()
	}
	data, err := invoke()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 2 || !bytes.Contains(data, []byte(`"decision":"block"`)) {
		t.Fatal("hook decision not returned", err, string(data))
	}
	closeListener()
	data, err = invoke()
	if err != nil || string(data) != "{}\n" {
		t.Fatal("offline desktop became code 127", err, string(data))
	}
}
