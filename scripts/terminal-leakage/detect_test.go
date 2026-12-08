//go:build unix

package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestVisibleTextShowsAPCBodyOnTerminalApp(t *testing.T) {
	raw := []byte("hi\x1b_Gi=31,f=24;AAAA\x1b\\ there\x1b[31m!\r\n")
	if got := visibleText(raw, true); got != "hi there!\n" {
		t.Fatalf("APC-capable terminal: got %q", got)
	}
	got := visibleText(raw, false)
	if got != "hiGi=31,f=24;AAAA there!\n" {
		t.Fatalf("Terminal.app: got %q", got)
	}
	if leaks := findLeaks(got); len(leaks) != 1 || !strings.HasPrefix(leaks[0], "Kitty graphics APC body") {
		t.Fatalf("leaks = %q", leaks)
	}
}

func TestFindLeaksCatchesStrayReplies(t *testing.T) {
	for _, tc := range []struct{ text, label string }{
		{"x10;rgb:2828/fefe/1414", "OSC color reply"},
		{"p112;1:3ui", "Kitty keyboard CSI-u"},
		{"?2026;2$y", "DECRPM reply"},
		{"?997;1n", "Color scheme DSR 997"},
		{" 48;40;120;640;960t", "In-band resize 48t"},
		{"?1;2c", "DA1 reply"},
		{">|ghostty 1.4", "XTVERSION reply"},
	} {
		leaks := findLeaks(tc.text)
		if len(leaks) == 0 || !strings.HasPrefix(leaks[0], tc.label) {
			t.Errorf("%q: leaks = %q, want %s", tc.text, leaks, tc.label)
		}
	}
	// Well-formed sequences are stripped before the scan, so they never count.
	clean := visibleText([]byte("\x1b]10;rgb:2828/fefe/1414\x07\x1b[?997;1n\x1b[?1;2cok"), true)
	if clean != "ok" || len(findLeaks(clean)) != 0 {
		t.Fatalf("clean = %q leaks = %q", clean, findLeaks(clean))
	}
}

func TestOutputErrorsRequiresFullReset(t *testing.T) {
	prof := terminalProfiles["ghostty"]
	full := append(bytes.Repeat([]byte("x"), 500), bytes.Join(requiredResetSequences, nil)...)
	if errs := outputErrors(full, prof); len(errs) != 0 {
		t.Fatalf("complete output: %q", errs)
	}
	partial := bytes.Replace(full, []byte("\x1b[=0;1u"), nil, 1)
	errs := outputErrors(partial, prof)
	if len(errs) != 1 || !strings.Contains(errs[0], `\x1b[=0;1u`) {
		t.Fatalf("missing kitty reset: %q", errs)
	}
	apc := append(full, "\x1b_Gi=31;OK\x1b\\"...)
	if errs := outputErrors(apc, terminalProfiles["terminal"]); len(errs) == 0 {
		t.Fatal("Terminal.app APC not reported")
	}
}

func TestKittyFlagsLeft(t *testing.T) {
	for reply, want := range map[string]string{"": "", "\x1b[?0u\x1b[?62;c": "", "\x1b[?5u\x1b[?62;c": "5"} {
		if got := kittyFlagsLeft(reply); got != want {
			t.Errorf("kittyFlagsLeft(%q) = %q, want %q", reply, got, want)
		}
	}
}
