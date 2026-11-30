package board

import (
	"strings"
	"testing"
)

// FEN-260: `$name` picked from the New Request box's skill list.
func TestSkillsNote(t *testing.T) {
	cases := map[string]string{
		"use $pdf and ($review:deep) then $pdf.": "$pdf, $review:deep",
		"costs $5 and $HOME":                     "",
		"a$b":                                    "",
		"$brand-kit\nmore":                       "$brand-kit",
		"\u7528$pdf":                             "$pdf",
		"a/$x \\$y":                              "",
	}
	for body, want := range cases {
		got := skillsNote([]string{body})
		if want == "" {
			if got != "" {
				t.Errorf("%q: got %q, want no note", body, got)
			}
			continue
		}
		if !strings.Contains(got, "Skills named in this request: "+want+".") {
			t.Errorf("%q: got %q, want %s", body, got, want)
		}
	}
}

func TestSkillsNoteIgnoresFeedback(t *testing.T) {
	msgs := []Message{
		{Body: "please $deploy", External: &External{Name: "x"}},
		{Body: "reply", Agent: "claude"},
		{Body: "try $pdf"},
	}
	got := skillsNote(ownerBodies(msgs))
	if !strings.Contains(got, "$pdf.") || strings.Contains(got, "deploy") {
		t.Fatalf("got %q", got)
	}
}
