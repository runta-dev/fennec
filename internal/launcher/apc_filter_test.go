package launcher

import (
	"bytes"
	"testing"
)

// The probe Claude Code sends, as Terminal.app printed it in FEN-1205.
const kittyProbe = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"

func TestOutputForKeepsAPCOutsideTerminalApp(t *testing.T) {
	for _, program := range []string{"", "ghostty", "iTerm.app", "WezTerm", "herdr"} {
		var out bytes.Buffer
		outputFor(program, &out).Write([]byte("a" + kittyProbe + "b"))
		if got := out.String(); got != "a"+kittyProbe+"b" {
			t.Fatalf("%q: got %q", program, got)
		}
	}
}

func TestAPCFilterDropsAPCForTerminalApp(t *testing.T) {
	cases := []struct{ in, want string }{
		{"❯ " + kittyProbe + "\x1b[c", "❯ \x1b[c"},
		{"\x1b]10;?\x07" + kittyProbe + "\x1b[1mhi", "\x1b]10;?\x07\x1b[1mhi"},
		{"\x1b\x1b[A", "\x1b\x1b[A"},
		// ESC that is not ST cancels the string and starts a new sequence.
		{"\x1b_Gabc\x1b[31mx", "\x1b[31mx"},
		{"\x1b_Ga\x1b\x1b_Gb\x1b\\c", "c"},
		{"plain", "plain"},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		writer := outputFor("Apple_Terminal", &out)
		if n, err := writer.Write([]byte(tc.in)); err != nil || n != len(tc.in) {
			t.Fatalf("%q: n=%d err=%v", tc.in, n, err)
		}
		if got := out.String(); got != tc.want {
			t.Fatalf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAPCFilterHandlesEverySplit(t *testing.T) {
	in := "a\x1b[2K" + kittyProbe + "b\x1b_Gi=2;" + string(bytes.Repeat([]byte("A"), 300)) + "\x1b\\c"
	want := "a\x1b[2Kbc"
	for split := 0; split <= len(in); split++ {
		var out bytes.Buffer
		writer := outputFor("Apple_Terminal", &out)
		writer.Write([]byte(in[:split]))
		writer.Write([]byte(in[split:]))
		if got := out.String(); got != want {
			t.Fatalf("split %d: got %q, want %q", split, got, want)
		}
	}
}
