package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

func randomCJKRune(r *rand.Rand) rune {
	return proptest.Pick(r, rune(0x4e00+r.Intn(0x9fff-0x4e00)), rune(0xac00+r.Intn(0xd7a3-0xac00)), rune(0x3041+r.Intn(0x3096-0x3041)), rune(0x30a1+r.Intn(0x30fa-0x30a1)))
}

// Every line of a non-fixture document that contains CJK text gets its own
// diagnostic with its line number, and no other line does.
func TestPropertySourceLanguageReportsEveryCJKLine(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		path := "docs/" + proptest.Word(r, 8) + ".md"
		var lines, want []string
		for i := range 1 + r.Intn(12) {
			var line string
			for range r.Intn(5) {
				line += proptest.Pick(r, " ", "é", "ß", "Ж", "λ", "😀", "…", "—", ".", "\t") + proptest.Word(r, 8)
			}
			if r.Intn(3) == 0 {
				line += string(randomCJKRune(r))
				want = append(want, fmt.Sprintf("%s:%d:", path, i+1))
			}
			lines = append(lines, line)
		}
		err := sourceLanguage(path, []byte(strings.Join(lines, "\n")))
		if len(want) == 0 {
			if err != nil {
				t.Fatalf("English document rejected: %v", err)
			}
			return
		}
		if err == nil {
			t.Fatalf("CJK lines %v accepted", want)
		}
		got := strings.Split(err.Error(), "\n")
		if len(got) != len(want) {
			t.Fatalf("got %d diagnostics, want %d (%v): %v", len(got), len(want), want, err)
		}
		for i := range want {
			if !strings.HasPrefix(got[i], want[i]) {
				t.Fatalf("diagnostic %d is %q, want prefix %q", i, got[i], want[i])
			}
		}
	})
}

// A CJK code point written as a Unicode escape inside a Go, JS/TS or Swift
// string literal is rejected like the literal character, while an escaped
// backslash or a Go raw string is left alone.
func TestPropertySourceLanguageRejectsEscapedCJK(t *testing.T) {
	proptest.Run(t, 400, func(t *testing.T, r *rand.Rand) {
		c := randomCJKRune(r)
		pad := proptest.Word(r, 6)
		var path, bad, good string
		switch r.Intn(5) {
		case 0:
			path = "internal/" + proptest.Word(r, 6) + "/x.go"
			bad = fmt.Sprintf(`package p`+"\n"+`const s = "%s\u%04x%s"`+"\n", pad, c, pad)
			good = fmt.Sprintf(`package p`+"\n"+`const s = "%s\\u%04x%s"`+"\n"+"const raw = `\\u%04x`\n", pad, c, pad, c)
		case 1:
			path = "internal/" + proptest.Word(r, 6) + "/x.go"
			bad = fmt.Sprintf(`package p`+"\n"+`const ch = '\U%08x'`+"\n", c)
			good = fmt.Sprintf(`package p`+"\n"+`const s = "\\U%08x"`+"\n", c)
		case 2:
			path = "website/app/" + proptest.Word(r, 6) + ".tsx"
			q := proptest.Pick(r, "'", `"`, "`")
			bad = fmt.Sprintf(`const s = %s%s\u%04x%s;`+"\n", q, pad, c, q)
			good = fmt.Sprintf(`const s = %s%s\\u%04x%s;`+"\n", q, pad, c, q)
		case 3:
			path = "native/macos/UI/" + proptest.Word(r, 6) + ".js"
			bad = fmt.Sprintf(`const s = '\u{%x}';`+"\n", c)
			good = fmt.Sprintf(`// \u{%x}`+"\n"+`const s = '%s';`+"\n", c, pad)
		default:
			path = "ios/Fennec/" + proptest.Word(r, 6) + ".swift"
			bad = fmt.Sprintf(`let s = "%s\u{%x}"`+"\n", pad, c)
			good = fmt.Sprintf(`let s = "%s\\u{%x}"`+"\n", pad, c)
		}
		if err := sourceLanguage(path, []byte(bad)); err == nil || !strings.Contains(err.Error(), string(c)) {
			t.Fatalf("sourceLanguage(%s, %q) = %v, want a diagnostic naming %q", path, bad, err, string(c))
		}
		if err := sourceLanguage(path, []byte(good)); err != nil {
			t.Fatalf("sourceLanguage(%s, %q) rejected a non-escape: %v", path, good, err)
		}
	})
}
