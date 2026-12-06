package board

import (
	"errors"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Any channel message can be quoted, the person's, the owner agent's or a
// thread event, except a quiet wake-up or one that is not there.
func TestPropertyMainQuoteAcceptsAllButQuietMessages(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		s := testStore(t)
		kinds := map[int]string{}
		channel, err := s.changeMain("p1", func(c *MainChannel) error {
			kindList := []string{"person", "agent", "event", "quiet"}
			for range r.Intn(5) {
				kindList = append(kindList, proptest.Pick(r, "person", "agent", "event", "quiet"))
			}
			r.Shuffle(len(kindList), func(i, j int) { kindList[i], kindList[j] = kindList[j], kindList[i] })
			for _, kind := range kindList {
				body := strings.TrimSpace(proptest.Printable(r, 40))
				if body == "" {
					body = "note"
				}
				m := MainMessage{ID: c.Next, Author: "jordan", Body: body}
				switch kind {
				case "agent":
					m.Author, m.Agent = "owner", true
				case "event":
					m.Author, m.System = MainEventAuthor, true
				case "quiet":
					m.Author, m.System, m.Quiet = MainEventAuthor, true, true
				}
				kinds[c.Next] = kind
				c.Messages = append(c.Messages, m)
				c.Next++
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		quotes := []int{channel.Next + 100 + r.Intn(100)}
		for id := range kinds {
			quotes = append(quotes, id)
		}
		r.Shuffle(len(quotes), func(i, j int) { quotes[i], quotes[j] = quotes[j], quotes[i] })
		for _, quote := range quotes {
			reply, err := s.PostMainQuoting("p1", "jordan", "about that", false, nil, quote)
			kind, exists := kinds[quote]
			if !exists || kind == "quiet" {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("quoting %s message %d: %v, want ErrInvalid", kind, quote, err)
				}
				continue
			}
			if err != nil || reply.Quote == nil || reply.Quote.ID != quote {
				t.Fatalf("quoting %s message %d: %+v %v", kind, quote, reply.Quote, err)
			}
		}
	})
}
