//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

var identityEnv = []string{
	"TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORTERM",
	"LC_TERMINAL", "LC_TERMINAL_VERSION", "ITERM_SESSION_ID",
	"KITTY_WINDOW_ID", "KITTY_PID", "WEZTERM_PANE", "VSCODE_INJECTION",
	"__CFBundleIdentifier",
}

type herdrTerminal struct {
	Address  string `json:"address"`
	Identity string `json:"identity"`
}

func herdrRPC(method string, params map[string]any) (json.RawMessage, error) {
	herdr, err := exec.LookPath("herdr-core")
	if err != nil {
		home, _ := os.UserHomeDir()
		herdr = home + "/.local/bin/herdr-core"
	}
	req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	cmd := exec.Command(herdr, "connect")
	cmd.Stdin = bytes.NewReader(append(req, '\n'))
	cmd.WaitDelay = time.Second
	timer := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var res struct {
		Result json.RawMessage `json:"result"`
	}
	return res.Result, json.Unmarshal(out, &res)
}

func herdrTerminals() []herdrTerminal {
	raw, err := herdrRPC("terminal.list", map[string]any{})
	if err != nil {
		return nil
	}
	var res struct {
		Terminals []herdrTerminal `json:"terminals"`
	}
	_ = json.Unmarshal(raw, &res)
	return res.Terminals
}

// removeNewTerminals kills and removes herdr terminals created since before,
// returning them so their identity can be checked.
func removeNewTerminals(before map[string]bool) []herdrTerminal {
	var created []herdrTerminal
	for _, t := range herdrTerminals() {
		if before[t.Address] {
			continue
		}
		created = append(created, t)
		_, _ = herdrRPC("terminal.kill", map[string]any{"terminal": t.Address})
		_, _ = herdrRPC("terminal.rm", map[string]any{"terminal": t.Address})
	}
	return created
}

func runPipelineCase(prof profile, agent, serverBin, clientBin string, settle time.Duration) (string, []string) {
	before := map[string]bool{}
	for _, t := range herdrTerminals() {
		before[t.Address] = true
	}

	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, k := range identityEnv {
			drop = drop || name == k
		}
		if !drop {
			env = append(env, kv)
		}
	}
	for k, v := range prof.env {
		env = append(env, k+"="+v)
	}
	env = append(env,
		"FENNEC_LIVE_LEAKAGE_TEST=1",
		"FENNEC_LIVE_AGENT="+agent,
		"FENNEC_LIVE_SERVE_CMD="+serverBin+" serve --protocol=11",
	)

	shell := "/bin/sh"
	for _, s := range []string{"zsh", "bash"} {
		if p, err := exec.LookPath(s); err == nil {
			shell = p
			break
		}
	}
	script := fmt.Sprintf(`"%s" -test.run=TestLiveTerminalLeakage; printf "\n__SHELL_READY__\n"; read -r line; printf "__TYPED__:%%s\n" "$line"`, clientBin)

	ptmx, tty, err := pty.Open()
	if err != nil {
		return "", []string{err.Error()}
	}
	_ = pty.Setsize(tty, &pty.Winsize{Rows: 40, Cols: 120})
	cmd := exec.Command(shell, "-c", script)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		ptmx.Close()
		tty.Close()
		return "", []string{err.Error()}
	}
	tty.Close()
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()

	chunks := make(chan []byte, 64)
	go func() {
		defer close(chunks)
		for {
			buf := make([]byte, 65536)
			n, err := ptmx.Read(buf)
			if n > 0 {
				chunks <- buf[:n]
			}
			if err != nil {
				return
			}
		}
	}()

	var raw []byte
	reply := func(s string) { _, _ = ptmx.Write([]byte(s)) }
	start := time.Now()
	detachAt, deadline := start.Add(settle), start.Add(settle+12*time.Second)
	detached, typed, kittyKeyboard := false, false, false
	tick := time.NewTicker(50 * time.Millisecond)
loop:
	for time.Now().Before(deadline) {
		select {
		case chunk, ok := <-chunks:
			if !ok {
				break loop
			}
			raw = append(raw, chunk...)
			has := func(s string) bool { return bytes.Contains(chunk, []byte(s)) }
			// Answer queries the way a real terminal emulator would.
			if has("\x1b]10;?") {
				reply("\x1b]10;rgb:2828/fefe/1414" + prof.oscTerminator)
			}
			if has("\x1b]11;?") {
				reply("\x1b]11;rgb:1111/1717/2020" + prof.oscTerminator)
			}
			if has("\x1b]12;?") {
				reply("\x1b]12;rgb:ffff/ffff/ffff" + prof.oscTerminator)
			}
			if has("\x1b[16t") {
				reply("\x1b[6;16;8t")
			}
			if has("\x1b[c") {
				reply("\x1b[?1;2c")
			}
			if has("\x1b[?u") && prof.supportsKittyK {
				reply("\x1b[?0u")
			}
			if (has("\x1b[>5u") || has("\x1b[>7u") || has("\x1b[=3;1u")) && prof.supportsKittyK {
				kittyKeyboard = true
			}
			if has("\x1b[<65535u") || has("\x1b[=0;1u") {
				kittyKeyboard = false
			}
			if has("\x1b_Gi=31,") && prof.supportsAPC {
				reply("\x1b_Gi=31;OK\x1b\\")
			}
		case <-tick.C:
		case <-exited:
			break loop
		}
		if !detached && !time.Now().Before(detachAt) {
			reply("\x1c") // Ctrl+\ detaches.
			detached = true
		}
		if detached && !typed && bytes.Contains(raw, []byte("__SHELL_READY__")) {
			// A keyboard left in Kitty mode sends CSI-u release events too.
			if kittyKeyboard {
				reply("p\x1b[112;1:3ui\x1b[105;1:3u\n")
			} else {
				reply("hello_after_detach\n")
			}
			typed = true
		}
		if typed && bytes.Contains(raw, []byte("__TYPED__:")) {
			time.Sleep(200 * time.Millisecond)
			break
		}
	}
	tick.Stop()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	ptmx.Close()
	<-exited

	created := removeNewTerminals(before)
	errs := outputErrors(raw, prof)
	var identities []string
	matched := false
	for _, t := range created {
		identities = append(identities, t.Identity)
		matched = matched || strings.HasPrefix(t.Identity, prof.identityPrefix)
	}
	if !matched {
		errs = append(errs, fmt.Sprintf("herdr identity mismatch: got %q, want prefix %q", identities, prof.identityPrefix))
	}
	postDetach := "OK"
	if !strings.Contains(visibleText(raw, prof.supportsAPC), "__TYPED__:hello_after_detach") {
		postDetach = "FAIL"
		errs = append(errs, "post-detach shell did not receive clean 'hello_after_detach'")
	}
	summary := fmt.Sprintf("bytes=%d apc=%d identity=%q post_detach=%s",
		len(raw), bytes.Count(raw, []byte("\x1b_G")), identities, postDetach)
	return summary, errs
}
