package transcript

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A failed Pi turn shows its error message as the agent's last reply before
// the error end marker, after whatever text the turn had produced.
func TestPropertyFailedPiTurnsShowTheirErrorMessage(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		word := func() string {
			return proptest.Pick(r, proptest.Word(r, 10), proptest.Printable(r, 20), proptest.Multibyte(r))
		}
		blocks := []map[string]string{}
		var want []Item
		for range r.Intn(3) {
			text := word()
			blocks = append(blocks, map[string]string{"type": "text", "text": text})
			if trimmed := strings.TrimSpace(text); trimmed != "" {
				want = append(want, Item{Kind: "agent", Text: trimmed})
			}
		}
		message := proptest.Pick(r, "", " ", "402 Insufficient balance", proptest.Pick(r, "", "  ")+word()+proptest.Pick(r, "", "\n"))
		if trimmed := strings.TrimSpace(message); trimmed != "" {
			want = append(want, Item{Kind: "agent", Text: trimmed})
		}
		want = append(want, Item{Kind: "end", Reason: "error"})
		line, err := json.Marshal(map[string]any{"type": "message", "message": map[string]any{
			"role": "assistant", "stopReason": "error", "errorMessage": message, "content": blocks,
		}})
		if err != nil {
			t.Fatal(err)
		}
		if got := parseAll(string(line)); !reflect.DeepEqual(got, want) {
			t.Fatalf("line %s\ngot  %+v\nwant %+v", line, got, want)
		}
	})
}
