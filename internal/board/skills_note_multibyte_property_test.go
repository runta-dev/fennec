package board

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A `$name` right after non-ASCII text names the skill in the run prompt, and
// one right after an ASCII word character does not.
func TestPropertySkillNoteReadsDollarAfterMultibyteText(t *testing.T) {
	p := Project{ID: "fennec", Key: "FEN", Name: "Fennec"}
	prompt := func(body string) string {
		return RunPrompt(p, Request{Number: 1, Title: "Skills", Messages: []Message{{ID: 1, Author: "me", Body: body}}}, "fennec-terminal thread")
	}
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		name := proptest.Pick(r, "pdf", "review", "brand-kit", "imagegen") + proptest.Pick(r, "", "-x", ":deep")
		lead := proptest.Pick(r, "", "use ")
		for range r.Intn(3) {
			lead += proptest.Multibyte(r)
		}
		lead += proptest.Multibyte(r)
		body := lead + "$" + name + proptest.Pick(r, "", " now", "。", ".")
		if got := prompt(body); !strings.Contains(got, "Skills named in this request: $"+name+".") {
			t.Fatalf("%q: prompt names no $%s:\n%s", body, name, got)
		}
		glued := lead + proptest.Word(r, 4) + "$" + name
		if got := prompt(glued); strings.Contains(got, "Skills named in this request") {
			t.Fatalf("%q: prompt names a skill:\n%s", glued, got)
		}
	})
}
