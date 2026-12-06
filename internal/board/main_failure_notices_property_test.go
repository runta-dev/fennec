package board

import (
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// Generated owner reply-failure notices, current or legacy, never show in the
// channel, and every other message shows in order with its body unchanged.
func TestPropertyGeneratedReplyFailureNoticesStayHidden(t *testing.T) {
	proptest.Run(t, 1000, func(t *testing.T, r *rand.Rand) {
		var c MainChannel
		var want []MainMessage
		for id := 1 + r.Intn(4); id > 0; id-- {
			m := MainMessage{ID: id, Author: "owner", Agent: true}
			if r.Intn(2) == 0 {
				switch r.Intn(6) {
				case 0:
					m.Body, m.Notice = proptest.Pick(r, MainFailedText, MainRetryText, proptest.Word(r, 20)), "reply_failed"
				case 1:
					m.Body, m.Notice = proptest.Pick(r, MainFailedText, MainRetryText, proptest.Word(r, 20)), "reply_retrying"
				case 2:
					m.Body = proptest.Pick(r, MainFailedText, MainRetryText)
				case 3:
					m.Body = "The owner agent could not answer: " + proptest.Pick(r, "context canceled", "502 Bad Gateway", proptest.Word(r, 20))
				case 4:
					m.Body = "The owner agent stopped without replying."
				case 5:
					m.Body = "The owner agent can't reach Magpie (" + proptest.Word(r, 12) + "), the only model gateway it is allowed to use: " +
						proptest.Word(r, 12) + ". Your message is kept: it will be answered as soon as Magpie is back (next try in " + proptest.Pick(r, "30s", "2m") + ")."
				}
			} else {
				switch r.Intn(4) {
				case 0:
					m.Author, m.Agent = proptest.Pick(r, "jordanlee", "sam"), false
					m.Body = proptest.Pick(r, MainFailedText, MainRetryText, "The owner agent stopped without replying.", proptest.Printable(r, 40))
				case 1:
					m.Body = proptest.Printable(r, 60)
				case 2:
					m.Body, m.Notice = proptest.Word(r, 30), proptest.Pick(r, MainSignInNotice, "watcher")
				case 3:
					m.Body = proptest.Pick(r, "The owner agent could not answer", "Unable to complete the reply.", "The owner agent stopped.")
				}
				want = append(want, m)
			}
			c.Messages = append(c.Messages, m)
		}
		got := c.Visible().Messages
		if !slices.EqualFunc(got, want, func(a, b MainMessage) bool {
			return a.ID == b.ID && a.Author == b.Author && a.Body == b.Body && a.Notice == b.Notice
		}) {
			t.Fatalf("channel %+v shows %+v, want %+v", c.Messages, got, want)
		}
	})
}
