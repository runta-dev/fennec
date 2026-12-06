package board

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A permission answer's message quotes the command verbatim in a code fence
// longer than any backtick run in it, after an Allowed or Denied verdict.
func TestPropertyPermissionAnswerQuotesCommandVerbatim(t *testing.T) {
	proptest.Run(t, 1000, func(t *testing.T, r *rand.Rand) {
		var b strings.Builder
		b.WriteString(proptest.Pick(r, "Bash: ", "Edit: ", ""))
		for range r.Intn(6) {
			b.WriteString(proptest.Pick(r, proptest.Printable(r, 8), strings.Repeat("`", 1+r.Intn(6)), `\"`, `$HOME`, "*.go", " && ", "\\n", proptest.Multibyte(r)))
		}
		command := b.String()
		allow := r.Intn(2) == 0
		answer := Answer{Allow: &allow}
		if !allow && r.Intn(2) == 0 {
			answer.Text = "Use make clean"
		}
		body := AnswerSummary(Question{Kind: "permission", Text: "approve " + command}, answer)
		verdict := map[bool]string{true: "Allowed", false: "Denied"}[allow]
		rest, ok := strings.CutPrefix(body, verdict+":\n\n")
		if !ok {
			t.Fatalf("%q: body %q has no %s verdict", command, body, verdict)
		}
		if answer.Text != "" {
			if rest, ok = strings.CutSuffix(rest, "\n\n"+answer.Text); !ok {
				t.Fatalf("%q: body %q lost the denial text", command, body)
			}
		}
		fence := rest[:len(rest)-len(strings.TrimLeft(rest, "`"))]
		longest := 0
		for _, run := range strings.FieldsFunc(command, func(c rune) bool { return c != '`' }) {
			longest = max(longest, len(run))
		}
		if len(fence) < 3 || len(fence) <= longest || rest != fence+"\n"+command+"\n"+fence {
			t.Fatalf("%q: body %q does not quote it in a fence longer than %d backticks", command, body, longest)
		}
	})
}
