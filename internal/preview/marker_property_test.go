package preview

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A standalone preview line, pasted as a bare legacy URL or written as a
// Markdown link or image, becomes exactly one attachment part with its
// session and reference, and every other line stays text in order.
func TestPropertyStandalonePreviewLinesBecomeAttachments(t *testing.T) {
	const hex = "0123456789abcdef"
	clean := strings.NewReplacer("`", "", "~", "", "]", "", "[", "", "\\", "", "{", "", "pv_", "")
	proptest.Run(t, 400, func(t *testing.T, r *rand.Rand) {
		session := proptest.Pick(r, "amber-cedar", "a1b", strings.ToLower(proptest.Word(r, 30))+"-"+fmt.Sprint(r.Intn(100)))
		ref := "pv_"
		for range 32 {
			ref += string(hex[r.Intn(len(hex))])
		}
		url := proptest.Pick(r, "fennec-preview://", "http://localhost:47823/p/", "http://127.0.0.1:47823/p/") + session + "/" + ref
		title := clean.Replace(proptest.Printable(r, 20))
		marker := proptest.Pick(r, url, "["+title+"]("+url+")", "!["+title+"]("+url+")")
		var before, after []string
		for range r.Intn(4) {
			before = append(before, clean.Replace(proptest.Printable(r, 40)))
		}
		for range r.Intn(4) {
			after = append(after, clean.Replace(proptest.Printable(r, 40)))
		}
		lines := append(append(append([]string{}, before...), strings.Repeat(" ", r.Intn(4))+marker+proptest.Pick(r, "", " ", "\t")), after...)
		parts := Parse(strings.Join(lines, "\n"))
		var attachments []Part
		var text strings.Builder
		for _, part := range parts {
			if part.Ref != "" {
				attachments = append(attachments, part)
			} else {
				text.WriteString(part.Text)
			}
		}
		if len(attachments) != 1 || attachments[0].Ref != ref || attachments[0].Session != session {
			t.Fatalf("Parse(%q) attachments %+v, want ref %s in session %s", marker, attachments, ref, session)
		}
		want := ""
		if len(before) > 0 {
			want = strings.Join(before, "\n") + "\n"
		}
		if len(after) > 0 {
			want += strings.Join(after, "\n")
		}
		if text.String() != want {
			t.Fatalf("text around %q is %q, want %q", marker, text.String(), want)
		}
	})
}
