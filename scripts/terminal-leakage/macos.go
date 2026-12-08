//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// innerConfig tells the relay running inside a terminal window what to run.
type innerConfig struct {
	Argv   []string          `json:"argv"`
	Env    map[string]string `json:"env"`
	Settle time.Duration     `json:"settle"`
}

// innerResult is what the relay reports back once it finishes.
type innerResult struct {
	Env        map[string]string `json:"env"`
	Bytes      int               `json:"bytes"`
	KittyAfter string            `json:"kitty_after"`
	ZshOut     string            `json:"zsh_out"`
	ExitCode   int               `json:"exit_code"`
}

func runMacOSCase(key string, prof profile, agent, clientBin, serveCmd string, settle time.Duration) (string, []string) {
	if _, err := os.Stat(prof.app); err != nil {
		return "", []string{"app not installed: " + prof.app}
	}
	self, err := os.Executable()
	if err != nil {
		return "", []string{err.Error()}
	}
	dir, err := os.MkdirTemp("", fmt.Sprintf("fen1211-%s-%s-", key, agent))
	if err != nil {
		return "", []string{err.Error()}
	}
	cfg := innerConfig{Argv: []string{agent}, Settle: settle}
	if clientBin != "" && serveCmd != "" {
		cfg.Argv = []string{clientBin, "-test.run=TestLiveTerminalLeakage"}
		cfg.Env = map[string]string{
			"FENNEC_LIVE_LEAKAGE_TEST": "1",
			"FENNEC_LIVE_AGENT":        agent,
			"FENNEC_LIVE_SERVE_CMD":    serveCmd,
		}
	}
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600); err != nil {
		return "", []string{err.Error()}
	}
	runner := filepath.Join(dir, "run.command")
	script := fmt.Sprintf("#!/bin/zsh\n'%s' -inner '%s'\nexit 0\n", self, dir)
	if err := os.WriteFile(runner, []byte(script), 0o755); err != nil {
		return "", []string{err.Error()}
	}

	// Launch the real terminal emulator running the relay.
	var launched *exec.Cmd
	switch key {
	case "ghostty":
		launched = exec.Command("/Applications/Ghostty.app/Contents/MacOS/ghostty", "-e", runner)
	case "terminal":
		_ = exec.Command("open", "-a", "Terminal", runner).Start()
	case "iterm2":
		_ = exec.Command("open", "-a", "iTerm", runner).Start()
	case "wezterm":
		launched = exec.Command("/Applications/WezTerm.app/Contents/MacOS/wezterm", "start", "--", runner)
	}
	if launched != nil {
		_ = launched.Start()
	}

	done := filepath.Join(dir, "done.json")
	for deadline := time.Now().Add(settle + 25*time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if _, err := os.Stat(done); err == nil {
			break
		}
	}
	if launched != nil && launched.Process != nil {
		_ = launched.Process.Signal(syscall.SIGTERM)
	}
	data, err = os.ReadFile(done)
	if err != nil {
		return "", []string{fmt.Sprintf("timed out waiting for %s (%s) to complete", prof.name, agent)}
	}
	var meta innerResult
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", []string{err.Error()}
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "raw.log"))
	errs := outputErrors(raw, prof)
	// A terminal that answers CSI ?u after detach must report flags 0.
	if flags := kittyFlagsLeft(meta.KittyAfter); flags != "" {
		errs = append(errs, "kitty keyboard flags not reset after detach: CSI ?"+flags+"u")
	}
	os.RemoveAll(dir)
	summary := fmt.Sprintf("TERM_PROGRAM=%q bytes=%d kitty_after=%q zsh=%q",
		meta.Env["TERM_PROGRAM"], meta.Bytes, meta.KittyAfter, meta.ZshOut)
	return summary, errs
}

// runInner runs inside the real terminal emulator window. It relays every
// byte between the terminal and the Fennec process in a nested PTY, so the
// emulator sees all output and sends its real replies, records the output,
// detaches with Ctrl+\, then asks the emulator for its Kitty keyboard flags.
func runInner(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return err
	}
	var cfg innerConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	captured := map[string]string{}
	for _, k := range []string{"TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORTERM", "LC_TERMINAL", "ITERM_SESSION_ID", "__CFBundleIdentifier"} {
		if v, ok := os.LookupEnv(k); ok {
			captured[k] = v
		}
	}
	env := os.Environ()
	for k, v := range cfg.Env {
		env = append(env, k+"="+v)
	}

	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	size, err := pty.GetsizeFull(os.Stdin)
	if err != nil {
		return err
	}
	saved, err := term.MakeRaw(in)
	if err != nil {
		return err
	}
	ptmx, tty, err := pty.Open()
	if err != nil {
		term.Restore(in, saved)
		return err
	}
	_ = pty.Setsize(tty, size)
	cmd := exec.Command(cfg.Argv[0], cfg.Argv[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		term.Restore(in, saved)
		return err
	}
	tty.Close()
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	master := int(ptmx.Fd())

	var raw []byte
	buf := make([]byte, 65536)
	fromMaster := func() bool {
		n, err := unix.Read(master, buf)
		if n <= 0 || err != nil {
			return false
		}
		raw = append(raw, buf[:n]...)
		_, _ = unix.Write(out, buf[:n])
		return true
	}
	detached := false
	start := time.Now()
relay:
	for time.Since(start) < cfg.Settle+8*time.Second {
		fds := []unix.PollFd{{Fd: int32(in), Events: unix.POLLIN}, {Fd: int32(master), Events: unix.POLLIN}}
		if _, err := unix.Poll(fds, 50); err != nil && err != unix.EINTR {
			break
		}
		if fds[0].Revents&unix.POLLIN != 0 {
			if n, _ := unix.Read(in, buf); n > 0 {
				_, _ = unix.Write(master, buf[:n])
			}
		}
		if fds[1].Revents&(unix.POLLIN|unix.POLLHUP) != 0 && !fromMaster() {
			break
		}
		if !detached && time.Since(start) >= cfg.Settle {
			_, _ = unix.Write(master, []byte{0x1c})
			detached = true
		}
		select {
		case <-exited:
			// Drain what is left of the output.
			for range 10 {
				fds := []unix.PollFd{{Fd: int32(master), Events: unix.POLLIN}}
				if n, _ := unix.Poll(fds, 50); n <= 0 || !fromMaster() {
					break
				}
			}
			break relay
		default:
		}
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	ptmx.Close()
	<-exited
	term.Restore(in, saved)

	// Ask the real emulator for its Kitty keyboard flags after detach. If
	// the protocol was reset it answers CSI ?0u (or nothing).
	var kittyAfter []byte
	if saved, err := term.MakeRaw(in); err == nil {
		_, _ = unix.Write(out, []byte("\x1b[?u\x1b[c"))
		for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); {
			fds := []unix.PollFd{{Fd: int32(in), Events: unix.POLLIN}}
			if n, _ := unix.Poll(fds, 50); n <= 0 {
				continue
			}
			n, _ := unix.Read(in, buf)
			if n <= 0 {
				break
			}
			kittyAfter = append(kittyAfter, buf[:n]...)
			if containsByte(kittyAfter, 'c') {
				break
			}
		}
		term.Restore(in, saved)
	}

	// A real local zsh command confirms the shell state is clean.
	zsh, err := exec.Command("/bin/zsh", "-fc", "echo FENNEC_DETACH_OK").Output()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "raw.log"), raw, 0o600); err != nil {
		return err
	}
	result, _ := json.Marshal(innerResult{
		Env:        captured,
		Bytes:      len(raw),
		KittyAfter: latin1(kittyAfter),
		ZshOut:     string(trimSpace(zsh)),
		ExitCode:   cmd.ProcessState.ExitCode(),
	})
	return os.WriteFile(filepath.Join(dir, "done.json"), result, 0o600)
}

func containsByte(b []byte, c byte) bool {
	for _, x := range b {
		if x == c {
			return true
		}
	}
	return false
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == ' ' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// latin1 maps each byte to one rune so binary replies survive JSON.
func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}
