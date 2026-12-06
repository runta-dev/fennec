package wrapped

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// A Codex conversation kept live, archived, compressed or several times over
// counts once, with the messages and tokens of its fullest copy.
func TestPropertyCodexConversationsCountOnceAcrossArchives(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		convs, messages, tokens := 1+r.Intn(4), 0, 0
		for c := 0; c < convs; c++ {
			id := fmt.Sprintf("conv-%d-%s", c, proptest.Word(r, 6))
			day := fmt.Sprintf("2026-%02d-%02d", 1+r.Intn(12), 1+r.Intn(28))
			m, total := 1+r.Intn(4), 1+r.Intn(500)
			messages, tokens = messages+m, tokens+total
			lines := []string{codexLine("session_meta", day+" 09:00", `{"id":"`+id+`","cwd":"/fixture"}`)}
			for i := 0; i < m; i++ {
				lines = append(lines, codexUser(fmt.Sprintf("%s 10:%02d", day, i), "word "+proptest.Word(r, 5)))
			}
			lines = append(lines, codexTokens(day+" 11:00", total, 0, 0))
			copies := 1 + r.Intn(3)
			full := r.Intn(copies)
			for k := 0; k < copies; k++ {
				body := lines
				if k != full && m > 1 {
					body = lines[:2+r.Intn(m-1)]
				}
				var dir string
				if r.Intn(2) == 0 {
					dir = filepath.Join(home, ".codex/sessions", day[:4], day[5:7], day[8:])
				} else {
					dir = filepath.Join(home, ".codex/archived_sessions", proptest.Pick(r, "", day[:4]))
				}
				name := fmt.Sprintf("rollout-%s-%d.jsonl", id, k)
				if r.Intn(2) == 0 {
					zstWrite(t, filepath.Join(dir, name+".zst"), body...)
				} else {
					write(t, filepath.Join(dir, name), body...)
				}
			}
		}
		rep, _ := collect(t, home)
		got := rep.Agents["codex"]
		if got.Sessions != convs || got.MessagesFromMe != messages {
			t.Fatalf("%d sessions and %d messages, want %d and %d", got.Sessions, got.MessagesFromMe, convs, messages)
		}
		if got.Tokens == nil || got.Tokens.Total != int64(tokens) {
			t.Fatalf("tokens %+v, want %d", got.Tokens, tokens)
		}
	})
}
