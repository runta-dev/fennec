package board

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// FEN-338: Mark done shows under an owner agent's reply only for the
// threads the reply asks the person to accept, as stored on the message
// (MainMessage.Reviews), never because the text names a thread.

// PostMainReply posts an owner agent's reply that answers the thread events
// replyTo and asks the person to accept the threads reviews.
func (s Store) PostMainReply(project, body string, reviews, replyTo []int) (MainMessage, error) {
	body = strings.TrimSpace(body)
	if err := checkMainProject(project); err != nil {
		return MainMessage{}, err
	}
	if body == "" || len(body) > MainMaxBody || !utf8.ValidString(body) {
		return MainMessage{}, ErrInvalid
	}
	var m MainMessage
	_, err := s.changeMain(project, func(c *MainChannel) error {
		m = MainMessage{ID: c.Next, Author: "owner", Agent: true, Body: body, At: s.now(),
			Reviews: slices.Clone(reviews), ReplyTo: slices.Clone(replyTo)}
		c.Next++
		c.Messages = append(c.Messages, m)
		return nil
	})
	return m, err
}

// IsReviewEvent reports whether m is a thread's "→ review" event.
func IsReviewEvent(m MainMessage) bool {
	return m.System && m.Event != nil && m.Event.Status == Review
}

// LinkMainReviews links the owner agent's replies posted before FEN-338 to
// the review events they answer, once per channel; it returns how many
// replies it linked. Those replies were posted by the run the event
// started, so the reply is looked for among the owner agent's messages
// after the event and before the person's next one: the one that leads
// with the thread (KEY-n in its first line, as "**FEN-316 → in review**"),
// else the only one that names it. A run that answered the person too may
// have posted a reply about something else first, naming the thread only
// in passing, so when several name it only one that leads with it is
// linked. Text is only read here, for
// the old messages: new replies carry their reviews when posted.
func (s Store) LinkMainReviews(project string) (int, error) {
	if c, err := s.Main(project); err != nil || c.ReviewsLinked {
		return 0, err
	}
	key := ""
	if p, err := s.Project(project); err == nil {
		key = p.Key
	}
	linked := 0
	var changed []MainMessage
	_, err := s.changeMain(project, func(c *MainChannel) error {
		if c.ReviewsLinked {
			return nil
		}
		c.ReviewsLinked = true
		touched := map[int]bool{}
		for i, e := range c.Messages {
			if !IsReviewEvent(e) {
				continue
			}
			n := e.Event.Number
			var leads, names []int
			for j := i + 1; j < len(c.Messages); j++ {
				m := c.Messages[j]
				if !m.Agent && !m.System {
					break // the person's next message: that run is over
				}
				if !m.Agent || !namesThread(m.Body, key, n) {
					continue
				}
				names = append(names, j)
				if namesThread(firstLine(m.Body), key, n) {
					leads = append(leads, j)
				}
			}
			pick := -1
			switch {
			case len(leads) > 0:
				pick = leads[0]
			case len(names) == 1:
				// FEN-340's replies no longer open with the thread: the
				// only reply of that run naming it is the report.
				pick = names[0]
			}
			if m := &c.Messages[max(pick, 0)]; pick >= 0 && !slices.Contains(m.Reviews, n) {
				m.Reviews = append(m.Reviews, n)
				m.ReplyTo = append(m.ReplyTo, e.ID)
				touched[pick] = true
			}
		}
		for j := range c.Messages {
			if touched[j] {
				changed = append(changed, c.Messages[j])
			}
		}
		linked = len(changed)
		return nil
	})
	if err != nil {
		return 0, err
	}
	// The day records keep the same messages (FEN-310).
	if err := s.upsertArchive(project, changed); err != nil {
		return linked, fmt.Errorf("history records: %w", err)
	}
	return linked, nil
}

// namesThread reports whether body names thread number as KEY-n, a whole
// word. Used only to link replies posted before FEN-338.
func namesThread(body, key string, number int) bool {
	if key == "" {
		return false
	}
	ref := fmt.Sprintf("%s-%d", key, number)
	for i := 0; ; {
		k := strings.Index(body[i:], ref)
		if k < 0 {
			return false
		}
		at := i + k
		end := at + len(ref)
		before := at == 0 || !isWordByte(body[at-1])
		after := end == len(body) || !(body[end] >= '0' && body[end] <= '9')
		if before && after {
			return true
		}
		i = at + 1
	}
}

func firstLine(body string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	return line
}

func isWordByte(b byte) bool {
	return b == '-' || b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
