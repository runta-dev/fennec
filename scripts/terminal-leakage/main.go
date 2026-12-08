//go:build unix

// terminal-leakage is the FEN-1211 multi-terminal control-sequence leakage
// regression test. Across terminal emulators (Terminal.app, Ghostty, iTerm2,
// WezTerm) and cloud agents (claude, codex) it verifies that:
//
//  1. Local terminal identity (TERM_PROGRAM, TERM_PROGRAM_VERSION, COLORTERM,
//     ...) reaches the cloud session and herdr-core.
//  2. No control-sequence fragments leak into visible terminal output
//     (e.g. "10;rgb:", ",f=24;", "Gi=31", "AAAA", ";1:3u", "?997;1n", "$y").
//  3. Terminal.app receives zero Kitty graphics APC sequences (ESC _ G ...).
//  4. Detaching (Ctrl+\) emits the full terminalstate.Reset (Kitty keyboard
//     stack/flags, bracketed paste, focus, sync output, color scheme 2031,
//     in-band resize 2048, DECCKM/DECKPNM) and later typing in the local
//     shell produces clean text.
//
// Usage:
//
//	# Full local/cloud pipeline: builds fennec-terminal and the launcher test
//	# binary from this checkout, then runs real fennec-terminal serve +
//	# herdr-core + claude and codex under four simulated terminal profiles.
//	go run ./scripts/terminal-leakage -mode pipeline
//
//	# Inside real macOS terminal emulators:
//	go run ./scripts/terminal-leakage -mode macos -terminals terminal,ghostty,iterm2 -agents claude,codex
//
//	# Real macOS terminals with a freshly built test client and a tunnelled
//	# cloud fennec-terminal serve (without touching /Applications/Fennec.app):
//	go run ./scripts/terminal-leakage -mode macos -terminals terminal,ghostty,iterm2 \
//	    -agents claude,codex -client-bin /tmp/launcher.test -serve-cmd "nc 127.0.0.1 19211"
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type profile struct {
	name           string
	app            string
	env            map[string]string
	identityPrefix string
	supportsAPC    bool
	oscTerminator  string
	supportsKittyK bool
}

var terminalProfiles = map[string]profile{
	"terminal": {
		name: "Terminal.app",
		app:  "/System/Applications/Utilities/Terminal.app",
		env: map[string]string{
			"TERM":                 "xterm-256color",
			"TERM_PROGRAM":         "Apple_Terminal",
			"TERM_PROGRAM_VERSION": "470.2",
			"__CFBundleIdentifier": "com.apple.Terminal",
		},
		identityPrefix: "Apple_Terminal",
		oscTerminator:  "\x07",
	},
	"ghostty": {
		name: "Ghostty",
		app:  "/Applications/Ghostty.app",
		env: map[string]string{
			"TERM":                 "xterm-ghostty",
			"TERM_PROGRAM":         "ghostty",
			"TERM_PROGRAM_VERSION": "1.4.0",
			"COLORTERM":            "truecolor",
			"__CFBundleIdentifier": "com.mitchellh.ghostty",
		},
		identityPrefix: "ghostty",
		supportsAPC:    true,
		oscTerminator:  "\x1b\\",
		supportsKittyK: true,
	},
	"iterm2": {
		name: "iTerm2",
		app:  "/Applications/iTerm.app",
		env: map[string]string{
			"TERM":                 "xterm-256color",
			"TERM_PROGRAM":         "iTerm.app",
			"TERM_PROGRAM_VERSION": "3.7.9",
			"COLORTERM":            "truecolor",
			"LC_TERMINAL":          "iTerm2",
			"ITERM_SESSION_ID":     "w0t0p0:fen1211-test",
			"__CFBundleIdentifier": "com.googlecode.iterm2",
		},
		identityPrefix: "iTerm.app",
		supportsAPC:    true,
		oscTerminator:  "\x07",
		supportsKittyK: true,
	},
	"wezterm": {
		name: "WezTerm",
		app:  "/Applications/WezTerm.app",
		env: map[string]string{
			"TERM":                 "xterm-256color",
			"TERM_PROGRAM":         "WezTerm",
			"TERM_PROGRAM_VERSION": "20240203",
			"COLORTERM":            "truecolor",
			"WEZTERM_PANE":         "0",
		},
		identityPrefix: "WezTerm",
		supportsAPC:    true,
		oscTerminator:  "\x1b\\",
		supportsKittyK: true,
	},
}

func main() {
	mode := flag.String("mode", "pipeline", "pipeline or macos")
	terminals := flag.String("terminals", "terminal,ghostty,iterm2,wezterm", "comma-separated terminal profiles")
	agents := flag.String("agents", "claude,codex", "comma-separated cloud agents")
	settle := flag.Duration("settle", 5*time.Second, "time to let the agent TUI settle before detach")
	serverBin := flag.String("server-bin", "", "prebuilt fennec-terminal (pipeline mode)")
	clientBin := flag.String("client-bin", "", "prebuilt internal/launcher test binary")
	serveCmd := flag.String("serve-cmd", "", "serve command for -client-bin (macos mode)")
	inner := flag.String("inner", "", "internal: run the relay inside a terminal window, configured by this directory")
	flag.Parse()

	if *inner != "" {
		if err := runInner(*inner); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *mode != "pipeline" && *mode != "macos" {
		fmt.Fprintf(os.Stderr, "unknown -mode %q\n", *mode)
		os.Exit(2)
	}

	server, client := *serverBin, *clientBin
	if *mode == "pipeline" && (server == "" || client == "") {
		dir, err := os.MkdirTemp("", "fen1211-build-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer os.RemoveAll(dir)
		if server, client, err = buildPipelineBinaries(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.RemoveAll(dir)
			os.Exit(1)
		}
	}

	allOK := true
	for _, key := range splitList(*terminals) {
		prof, ok := terminalProfiles[key]
		if !ok {
			fmt.Printf("[SKIP] unknown terminal profile: %s\n", key)
			continue
		}
		for _, agent := range splitList(*agents) {
			var errs []string
			var summary string
			if *mode == "pipeline" {
				summary, errs = runPipelineCase(prof, agent, server, client, *settle)
			} else {
				summary, errs = runMacOSCase(key, prof, agent, *clientBin, *serveCmd, *settle)
			}
			status := "PASS"
			if len(errs) > 0 {
				status, allOK = "FAIL", false
				summary += " | ERRORS: " + strings.Join(errs, " ; ")
			}
			fmt.Printf("[%s] %s + %s: %s\n", status, prof.name, agent, summary)
		}
	}
	if !allOK {
		os.Exit(1)
	}
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// buildPipelineBinaries builds fennec-terminal and the launcher test binary
// from the checkout this command runs in.
func buildPipelineBinaries(dir string) (server, client string, err error) {
	server, client = filepath.Join(dir, "fennec-terminal"), filepath.Join(dir, "launcher.test")
	fmt.Println("[build] building fennec-terminal & launcher.test ...")
	for _, args := range [][]string{
		{"build", "-o", server, "./cmd/fennec-terminal"},
		{"test", "-c", "-o", client, "./internal/launcher"},
	} {
		cmd := exec.Command("go", args...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return "", "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
		}
	}
	return server, client, nil
}
