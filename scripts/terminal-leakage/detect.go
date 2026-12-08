//go:build unix

package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
)

// leakPatterns are control-sequence fragments that must never show up as
// visible text in the person's terminal.
var leakPatterns = []struct {
	label   string
	pattern *regexp.Regexp
}{
	{"OSC color reply", regexp.MustCompile(`(?:^|[^0-9])(?:4;\d+;|10|11|12);rgb:[0-9a-fA-F/]+`)},
	{"Kitty graphics APC body", regexp.MustCompile(`(?:Gi=31|,f=24;|a=q,t=d|f=24;AAAA)`)},
	{"Kitty keyboard CSI-u", regexp.MustCompile(`\d+;\d+:[123]u`)},
	{"DECRPM reply", regexp.MustCompile(`\??\d+;[0-4]\$y`)},
	{"Color scheme DSR 997", regexp.MustCompile(`\?997;[12]n`)},
	{"In-band resize 48t", regexp.MustCompile(`\b48;\d+;\d+;\d+;\d+t`)},
	{"DA1 reply", regexp.MustCompile(`\?1;2c|\?6[0-9];`)},
	{"XTVERSION reply", regexp.MustCompile(`>\|(?:ghostty|Apple_Terminal|iTerm|WezTerm)`)},
}

// requiredResetSequences is what terminalstate.Reset must emit on detach.
var requiredResetSequences = [][]byte{
	[]byte("\x1b[?2026l"),
	[]byte("\x1b[?1l"),
	[]byte("\x1b>"),
	[]byte("\x1b[?1004l"),
	[]byte("\x1b[?2004l"),
	[]byte("\x1b[?2031l"),
	[]byte("\x1b[?2048l"),
	[]byte("\x1b[<65535u"),
	[]byte("\x1b[=0;1u"),
	[]byte("\x1b[>4;0m"),
	[]byte("\x1b[?1049l"),
}

var (
	ansiStrip = regexp.MustCompile(`(?s)` +
		`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)` + // OSC
		`|\x1bP.*?(?:\x1b\\|\x07)` + // DCS
		`|\x1b_.*?(?:\x1b\\|\x07)` + // APC
		`|\x1b\[[0-?]*[ -/]*[@-~]` + // CSI
		`|\x1b[@-Z\\-_=>]` + // 2-byte ESC
		`|\r`)
	apcEnvelope = regexp.MustCompile(`(?s)\x1b_(.*?)(?:\x1b\\|\x07)`)
	kittyFlags  = regexp.MustCompile(`\x1b\[\?(\d+)u`)
)

// visibleText strips valid control sequences to leave what the person sees.
// Without APC support it mimics Terminal.app, which swallows ESC _ and its
// terminator but draws the APC body as text.
func visibleText(raw []byte, supportsAPC bool) string {
	text := strings.ToValidUTF8(string(raw), "�")
	if !supportsAPC {
		text = apcEnvelope.ReplaceAllString(text, "$1")
	}
	return ansiStrip.ReplaceAllString(text, "")
}

// findLeaks reports each leak pattern found in visible text, with context.
func findLeaks(visible string) []string {
	var findings []string
	for _, lp := range leakPatterns {
		loc := lp.pattern.FindStringIndex(visible)
		if loc == nil {
			continue
		}
		start, end := max(0, loc[0]-20), min(len(visible), loc[1]+20)
		findings = append(findings, fmt.Sprintf("%s: %q", lp.label, visible[start:end]))
	}
	return findings
}

// missingResets lists the required reset sequences absent from raw output.
func missingResets(raw []byte) []string {
	var missing []string
	for _, seq := range requiredResetSequences {
		if !bytes.Contains(raw, seq) {
			missing = append(missing, fmt.Sprintf("%q", seq))
		}
	}
	return missing
}

// kittyFlagsLeft returns the non-zero Kitty keyboard flags a terminal
// reported after detach, or "" when they were reset (or not reported).
func kittyFlagsLeft(reply string) string {
	if m := kittyFlags.FindStringSubmatch(reply); m != nil && m[1] != "0" {
		return m[1]
	}
	return ""
}

// outputErrors are the checks shared by both modes.
func outputErrors(raw []byte, prof profile) []string {
	var errs []string
	if len(raw) < 500 {
		errs = append(errs, fmt.Sprintf("too little terminal output (%d bytes); agent may not have started", len(raw)))
	}
	if bytes.Contains(raw, []byte("--- FAIL:")) {
		errs = append(errs, "client test reported FAIL")
	}
	if n := bytes.Count(raw, []byte("\x1b_G")); !prof.supportsAPC && n > 0 {
		errs = append(errs, fmt.Sprintf("Terminal.app received %d Kitty graphics APC sequence(s)", n))
	}
	if missing := missingResets(raw); len(missing) > 0 {
		errs = append(errs, "missing reset sequences on detach: "+strings.Join(missing, " "))
	}
	if leaks := findLeaks(visibleText(raw, prof.supportsAPC)); len(leaks) > 0 {
		errs = append(errs, "visible leaks: "+strings.Join(leaks, "; "))
	}
	return errs
}
