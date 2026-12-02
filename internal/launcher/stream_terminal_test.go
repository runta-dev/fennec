package launcher

import (
	"context"
	"encoding/json"
	cloudruntime "fennec/internal/runtime"
	"fennec/internal/terminalstate"
	"fennec/internal/terminalstream"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestStreamExitChild(t *testing.T) {
	home := os.Getenv("FENNEC_STREAM_EXIT_HOME")
	if home == "" {
		return
	}
	id := strings.Repeat("a", 32)
	plan := LaunchPlan{StreamPath: filepath.Join(home, ".config/fennec/ipc", "terminal-"+id), RuntimeID: "01a1b144-56c1-7fc2-a4ab-cf8d84f8543e", SessionID: id, Agent: "codex", Resume: true}
	if err := ExecuteStream(plan, LaunchIntent{RequestID: id, Agent: "codex"}, home, func() {}); err != nil {
		fmt.Fprintln(os.Stderr, "STREAM_FAILED", err)
		os.Exit(2)
	}
	os.Exit(0)
}

func TestExitFrameSurvivesFinalCreditWriteFailure(t *testing.T) {
	testStreamTerminalCleanup(t, false)
}

func TestDisconnectedStreamClearsMouseReportingBeforeError(t *testing.T) {
	testStreamTerminalCleanup(t, true)
}

func testStreamTerminalCleanup(t *testing.T, disconnect bool) {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "fn-stream-exit-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	directory := filepath.Join(home, ".config/fennec/ipc")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(directory, "terminal-"+id), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		var hello terminalstream.Frame
		if json.NewDecoder(conn).Decode(&hello) != nil {
			return
		}
		conn.CloseRead()
		encoder := json.NewEncoder(conn)
		encoder.Encode(terminalstream.Frame{Type: "receipt", ID: id, Terminal: &cloudruntime.LocalTerminal{ID: id, Agent: "codex", Address: "t1", State: "live"}})
		encoder.Encode(terminalstream.Frame{Type: "data", ID: id, Data: []byte("\x1b[>3u\x1b[>5u\x1b[?1049h\x1b[>3u\x1b[=3;1u\x1b[>4;2m\x1b[?1003h\x1b[?1006hTAIL")})
		if !disconnect {
			encoder.Encode(terminalstream.Frame{Type: "exit", ID: id, Code: 0})
		}
	}()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run=^TestStreamExitChild$")
	command.Env = append(os.Environ(), "FENNEC_STREAM_EXIT_HOME="+home, "TERM=xterm-256color")
	terminal, err := pty.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	output, _ := io.ReadAll(terminal)
	err = command.Wait()
	text := string(output)
	reset := strings.Index(text, terminalstate.Reset)
	if (err != nil) != disconnect || !strings.Contains(text, "TAIL") || reset < strings.Index(text, "TAIL") {
		t.Fatalf("terminal cleanup failed: %v %q", err, output)
	}
	if disconnect && (strings.Index(text, "STREAM_FAILED") < reset) {
		t.Fatalf("error printed before reporting disabled: %q", output)
	}
}
func TestCtrlCDetachPrintsAttachNoticeAfterAltScreenExit(t *testing.T) {
	for _, interrupt := range []os.Signal{nil, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		name := "keyboard"
		if interrupt != nil {
			name = interrupt.String()
		}
		t.Run(name, func(t *testing.T) { testTerminalDetach(t, interrupt) })
	}
}

func testTerminalDetach(t *testing.T, interrupt os.Signal) {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "fn-stream-detach-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	directory := filepath.Join(home, ".config/fennec/ipc")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(directory, "terminal-"+id), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		dec := json.NewDecoder(conn)
		enc := json.NewEncoder(conn)
		var hello terminalstream.Frame
		if dec.Decode(&hello) != nil {
			return
		}
		_ = enc.Encode(terminalstream.Frame{Type: "receipt", ID: id, Terminal: &cloudruntime.LocalTerminal{ID: id, Agent: "codex", Address: "t1", State: "live"}})
		_ = enc.Encode(terminalstream.Frame{Type: "data", ID: id, Data: []byte("\x1b[>3u\x1b[?1049h\x1b[>3u\x1b[>5uALT_TUI")})
		for {
			var frame terminalstream.Frame
			if dec.Decode(&frame) != nil {
				return
			}
			if frame.Type == "input" && strings.Contains(string(frame.Data), "\x1c") {
				_ = enc.Encode(terminalstream.Frame{Type: "exit", ID: id, Code: 0})
				return
			}
		}
	}()

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run=^TestStreamDetachMainChild$")
	command.Env = append(os.Environ(), "FENNEC_STREAM_DETACH_HOME="+home, "TERM=xterm-256color")
	terminal, err := pty.Start(command)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()

	var collected strings.Builder
	sentCtrlC := false
	buf := make([]byte, 1024)
	for {
		n, readErr := terminal.Read(buf)
		if n > 0 {
			collected.Write(buf[:n])
			if !sentCtrlC && strings.Contains(collected.String(), "ALT_TUI") {
				sentCtrlC = true
				if interrupt == nil {
					_, _ = terminal.Write([]byte{3})
				} else if err := command.Process.Signal(interrupt); err != nil {
					t.Fatal(err)
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("expected exit 0 on Ctrl+C detach, got %v (%q)", err, collected.String())
	}
	text := collected.String()
	resetIdx := strings.Index(text, terminalstate.Reset)
	noticeIdx := strings.Index(text, "fen attach "+id)
	if resetIdx < 0 || noticeIdx < 0 || noticeIdx < resetIdx {
		t.Fatalf("expected attach notice AFTER ?1049l alt-screen exit, got: %q", text)
	}
}

func TestStreamDetachMainChild(t *testing.T) {
	home := os.Getenv("FENNEC_STREAM_DETACH_HOME")
	if home == "" {
		return
	}
	id := strings.Repeat("a", 32)
	plan := LaunchPlan{StreamPath: filepath.Join(home, ".config/fennec/ipc", "terminal-"+id), RuntimeID: "01a1b144-56c1-7fc2-a4ab-cf8d84f8543e", SessionID: id, Agent: "codex", Resume: true}
	err := ExecuteStream(plan, LaunchIntent{RequestID: id, Agent: "codex"}, home, func() {})
	if detached, ok := err.(DetachedError); ok {
		if text := detached.Notice(); text != "" {
			fmt.Fprintln(os.Stderr, text)
		}
		os.Exit(detached.ExitCode())
	}
	os.Exit(2)
}
