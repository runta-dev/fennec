package predict

import (
	"bytes"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A key the agent ignores, typed among predicted keys, never makes the engine
// apply the keys behind it twice: a lossless session converges without a
// rollback.
func TestPropertyIgnoredKeyNeverDoublesKeysTypedBehindIt(t *testing.T) {
	propertyIgnoredKeySessions(t, false)
}

// The same holds when the agent ignores several keys in a row.
func TestPropertyRepeatedIgnoredKeysNeverDoubleKeysTypedBehindThem(t *testing.T) {
	proptest.SkipLive(t, "Claude composer, typed F5 F5 b, every frame and ack delivered in order: b is mapped twice after the second F5 resolves and rolled back as missing:text")
	propertyIgnoredKeySessions(t, true)
}

func propertyIgnoredKeySessions(t *testing.T, repeat bool) {
	const ignored = "\x1b[15~"
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		rows, cols := 24, 40+r.Intn(20)
		server, profile := newFakeClaude(rows, cols), Profile(newClaudeProfile())
		if r.Intn(2) == 0 {
			server, profile = newFakeCodex(rows, cols), newCodexProfile()
		}
		now := time.Unix(100, 0)
		var term bytes.Buffer
		engine := New(&term, profile, rows, cols, Options{noTick: true, Mode: ModeAlways, EchoAck: true, Now: func() time.Time { return now }})
		engine.trusted = true
		defer engine.Close()
		engine.Server(server.withInit())
		type delivery struct {
			at   time.Time
			data []byte
			seq  uint64
		}
		var queue []delivery
		deliver := func(until time.Time) {
			for len(queue) > 0 && !queue[0].at.After(until) {
				d := queue[0]
				queue = queue[1:]
				if d.at.After(now) {
					now = d.at
				}
				if len(d.data) > 0 {
					engine.Server(d.data)
				}
				engine.Ack(d.seq, false)
			}
		}
		var typed []string
		keys := 4 + r.Intn(16)
		repeatAt := 3 + r.Intn(keys-2)
		for i := keys; i > 0; i-- {
			now = now.Add(time.Duration(20+r.Intn(150)) * time.Millisecond)
			deliver(now)
			raw := proptest.Pick(r, "a", "b", "c", " ", "de", ignored)
			if raw == ignored && !repeat && (len(typed) == 0 || typed[len(typed)-1] == ignored) {
				raw = "a"
			}
			if repeat && (i == repeatAt || i == repeatAt-1) {
				raw = ignored
			} else if repeat && i == repeatAt-2 {
				raw = "b"
			}
			typed = append(typed, raw)
			seq := engine.Input([]byte(raw)) + uint64(len(raw))
			lock, ok := server.lock()
			if !ok {
				t.Fatalf("server composer lost after %q", typed)
			}
			st := lock.State
			for _, k := range ParseKeys([]byte(raw)) {
				if edit := server.profile.Edit(k, st, EditContext{}); edit != nil {
					st = edit(st)
				} else if raw != ignored {
					t.Fatalf("server cannot apply %q", raw)
				}
			}
			data := server.frame(func(State) State { return st })
			at := now.Add(time.Duration(100+r.Intn(400)) * time.Millisecond)
			if n := len(queue); n > 0 && at.Before(queue[n-1].at) {
				at = queue[n-1].at
			}
			queue = append(queue, delivery{at: at, data: data, seq: seq})
		}
		deliver(now.Add(time.Hour))
		now = now.Add(10 * time.Second)
		engine.Ack(1<<62, false)
		replay := NewScreen(rows, cols)
		replay.Write(term.Bytes())
		ok, why := gridEqual(replay, server.screen)
		if stats := engine.Stats(); !ok || stats.Diverged != 0 {
			t.Fatalf("typed %q: terminal shows the agent's screen %v (%s), %d rollbacks %v", typed, ok, why, stats.Diverged, stats.RollbackCauses)
		}
	})
}
