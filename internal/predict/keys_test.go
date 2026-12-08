package predict

import (
	"strings"
	"testing"
)

func TestParseKeys(t *testing.T) {
	cases := []struct {
		in   string
		want []Key
	}{
		{"hi你", []Key{{Kind: KeyText, Text: "hi你", Bytes: 5}}},
		{"\x1b[13;2u", []Key{{Kind: KeyNewline, Bytes: 7}}},
		{"\x1b\r", []Key{{Kind: KeyNewline, Bytes: 2}}},
		{"\n", []Key{{Kind: KeyNewline, Bytes: 1}}},
		{"\r", []Key{{Kind: KeyEnter, Bytes: 1}}},
		{"\x7f", []Key{{Kind: KeyBackspace, Bytes: 1}}},
		{"\x1b[3~", []Key{{Kind: KeyDelete, Bytes: 4}}},
		{"\x1b[D\x1b[C", []Key{{Kind: KeyLeft, Bytes: 3}, {Kind: KeyRight, Bytes: 3}}},
		{"\x1b[<35;10;5M", []Key{{Kind: KeyNeutral, Bytes: 11}}},
		{"\x1b[I", []Key{{Kind: KeyNeutral, Bytes: 3}}},
		{"\x1b[97;1:3u", []Key{{Kind: KeyNeutral, Bytes: 9}}},
		{"\x1b[97u", []Key{{Kind: KeyText, Text: "a", Bytes: 5}}},
		{"\x1b[97:65;2u", []Key{{Kind: KeyText, Text: "A", Bytes: 10}}},
		{"\x1b[118;5u", []Key{{Kind: KeyImagePaste, Bytes: 8}}},
		{"\x16", []Key{{Kind: KeyImagePaste, Bytes: 1}}},
		{"\x1b[127;3u", []Key{{Kind: KeyAltBackspace, Bytes: 8}}},
		{"\x1b[200~a\nb\x1b[201~x", []Key{{Kind: KeyPaste, Text: "a\nb", Bytes: 15}, {Kind: KeyText, Text: "x", Bytes: 1}}},
		{"\x01", []Key{{Kind: KeyCtrl, Rune: 'a', Bytes: 1}}},
		{"\x1b[97;5u", []Key{{Kind: KeyCtrl, Rune: 'a', Bytes: 7}}},
		{"\x1b", []Key{{Kind: KeyEscape, Bytes: 1}}},
		{"\x1b]", []Key{{Kind: KeyAlt, Rune: ']', Bytes: 2}}},
		{"\x1b]10;rgb:cdcd/d6d6/e4e4\x1b\\", []Key{{Kind: KeyNeutral, Bytes: 25}}},
		{"\x1b]11;rgb:1111/1717/2020\x07", []Key{{Kind: KeyNeutral, Bytes: 24}}},
		// Terminal.app answers OSC 10 with BEL; this is the reply from FEN-1205.
		{"\x1b]10;rgb:2828/fefe/1414\x07", []Key{{Kind: KeyNeutral, Bytes: 24}}},
		{
			"\x1b]10;rgb:cdcd/d6d6/e4e4\x1b\\\x1b]11;rgb:1111/1717/2020\x1b\\\x1b]12;rgb:cdcd/d6d6/e4e4\x1b\\hi",
			[]Key{
				{Kind: KeyNeutral, Bytes: 25},
				{Kind: KeyNeutral, Bytes: 25},
				{Kind: KeyNeutral, Bytes: 25},
				{Kind: KeyText, Text: "hi", Bytes: 2},
			},
		},
		{"\x1bP1+r544e=787465726d\x1b\\", []Key{{Kind: KeyNeutral, Bytes: 22}}},
		{"\x1bP>|Apple_Terminal 470.2\x1b\\", []Key{{Kind: KeyNeutral, Bytes: 26}}},
		{"\x1bP!|00000000\x1b\\", []Key{{Kind: KeyNeutral, Bytes: 14}}},
		{"\x1b]4;0;rgb:0000/0000/0000\x07", []Key{{Kind: KeyNeutral, Bytes: 25}}},
		{"\x1b]52;c;aGVsbG8=\x1b\\", []Key{{Kind: KeyNeutral, Bytes: 17}}},
		// Truncated/overflowed string control must never fall through to KeyAlt + KeyText.
		{"\x1b]52;c;truncated-payload", []Key{{Kind: KeyNeutral, Bytes: 24}}},
		{"\x1b_Gi=1;OK\x1b\\", []Key{{Kind: KeyNeutral, Bytes: 11}}},
		{"\x1b[6;16;8t\x1b[?62;22c\x1b[?997;1n\x1b[48;24;80;384;640t\x1b[?2004;1$y\x1b[8;2$y\x1b[?1u\x1b[24;1R\x1b[?1;1R", []Key{
			{Kind: KeyNeutral, Bytes: 9},
			{Kind: KeyNeutral, Bytes: 9},
			{Kind: KeyNeutral, Bytes: 9},
			{Kind: KeyNeutral, Bytes: 19},
			{Kind: KeyNeutral, Bytes: 11},
			{Kind: KeyNeutral, Bytes: 7},
			{Kind: KeyNeutral, Bytes: 5},
			{Kind: KeyNeutral, Bytes: 7},
			{Kind: KeyNeutral, Bytes: 7},
		}},
		// Shift+F3 (CSI 1;2R) remains KeyUnknown, not CPR.
		{"\x1b[1;2R", []Key{{Kind: KeyUnknown, Bytes: 6}}},
	}
	for _, tc := range cases {
		got := ParseKeys([]byte(tc.in))
		if len(got) != len(tc.want) {
			t.Fatalf("%q: got %+v", tc.in, got)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%q: key %d = %+v, want %+v", tc.in, i, got[i], tc.want[i])
			}
		}
	}
}

func TestPasteSplitAcrossReads(t *testing.T) {
	var p PasteSplitter
	var keys []Key
	for _, chunk := range []string{"a\x1b[200~line one\n", "line two\n", "three\x1b[201~b"} {
		keys = append(keys, p.Keys([]byte(chunk))...)
	}
	want := []KeyKind{KeyText, KeyNeutral, KeyNeutral, KeyPaste, KeyText}
	if len(keys) != len(want) {
		t.Fatalf("keys %+v, want kinds %v", keys, want)
	}
	for i := range want {
		if keys[i].Kind != want[i] {
			t.Fatalf("keys %+v, want kinds %v", keys, want)
		}
	}
	if keys[3].Text != "line one\nline two\nthree" {
		t.Fatalf("paste %q", keys[3].Text)
	}
	bytes := 0
	for _, k := range keys {
		bytes += k.Bytes
	}
	if bytes != len("a\x1b[200~line one\n")+len("line two\n")+len("three\x1b[201~b") {
		t.Fatalf("keys cover %d bytes", bytes)
	}
}

// TestPasteSplitOverflow: a paste too large to hold is not predicted.
func TestPasteSplitOverflow(t *testing.T) {
	var p PasteSplitter
	p.Keys([]byte("\x1b[200~"))
	big := strings.Repeat("x", maxSplitPaste)
	p.Keys([]byte(big))
	keys := p.Keys([]byte("y\x1b[201~"))
	if len(keys) != 1 || keys[0].Kind != KeyPasteFragment {
		t.Fatalf("keys %+v", keys)
	}
	if keys = p.Keys([]byte("\x1b[200~ok\x1b[201~")); len(keys) != 1 || keys[0].Kind != KeyPaste || keys[0].Text != "ok" {
		t.Fatalf("next paste %+v", keys)
	}
}
