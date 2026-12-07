package board

import (
	"fennec/internal/telemetry"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// FEN-338: Mark done shows under an owner agent's reply only for the
// threads the reply asks the person to accept, as stored on the message
// (MainMessage.Reviews), never because the text names a thread.

// MainReply is an owner agent's reply: Text, then Items (a list of
// threads for the person to accept, each with its own Mark done right after
// it), then After. Reviews are more threads whose Mark done goes under the
// message; ReplyTo the thread events it answers.
type MainReply struct {
	Traces   []telemetry.Trace
	Previews []PreviewReference
	Text     string
	Notice   string
	Items    []MainReplyItem
	After    string
	Reviews  []int
	ReplyTo  []int
	// Seen is the newest channel message the agent had been given when it
	// replied. A reply that has seen everything taken so far is the answer
	// the person waits for: posting it turns Working off (FEN-346), so the
	// typing bubble goes with the reply instead of lingering until the run
	// ends. 0 leaves Working alone.
	Seen int
	// Watchers: the ingestions that alone woke the run (FEN-410).
	Watchers []string
	// Model is the model the owner agent wrote it on (FEN-485).
	Model string
	// Notify plays a notification sound on clients (FEN-550); default false (silent).
	Notify bool
	// Replace edits an existing owner-agent message in place by ID (FEN-688).
	Replace int
	// ReplaceReviewList updates the latest active review checklist: when a new
	// review item is added, it posts a fresh checklist at the bottom and
	// collapses the previous one to a single "Moved below" line; otherwise it
	// edits the current checklist in place (FEN-688, FEN-1139).
	ReplaceReviewList bool
}

// MainReplyItem is one item of a reply's review list; Number 0 is an item
// without a button (its thread could not be accepted).
type MainReplyItem struct {
	Number int
	Text   string
	// Reopen marks a self-accepted summary item that offers one-click Reopen
	// while the thread is resolved (FEN-688).
	Reopen bool
}

// Compose builds the message body, blocks separated by a blank line, and
// where each item ends in it.
func (r MainReply) Compose() (string, []ReviewItem, []int) {
	var b strings.Builder
	var anchors []ReviewItem
	reviews := slices.Clone(r.Reviews)
	add := func(text string) bool {
		text = strings.TrimSpace(publicReportText(text))
		if text == "" {
			return false
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(text)
		return true
	}
	add(r.Text)
	for _, it := range r.Items {
		if add(it.Text) && it.Number > 0 && !slices.ContainsFunc(anchors, func(a ReviewItem) bool { return a.Number == it.Number }) {
			anchors = append(anchors, ReviewItem{Number: it.Number, End: b.Len(), Reopen: it.Reopen})
			if !slices.Contains(reviews, it.Number) {
				reviews = append(reviews, it.Number)
			}
		}
	}
	add(r.After)
	return b.String(), anchors, reviews
}

// isReopenSummary reports whether every anchored item in anchors is a reopenable
// self-accepted summary item (FEN-688), rather than a human review checklist.
func isReopenSummary(anchors []ReviewItem) bool {
	if len(anchors) == 0 {
		return false
	}
	for _, a := range anchors {
		if !a.Reopen {
			return false
		}
	}
	return true
}

// isReviewChecklistMessage reports whether m is an owner-agent review or
// review-checklist message eligible for in-place editing (FEN-688).
func isReviewChecklistMessage(m MainMessage) bool {
	if !m.Agent || m.System || m.Quiet || m.Notice != "" || m.Proposal != nil || m.Form != nil || m.Computer != nil {
		return false
	}
	if len(m.Reviews) == 0 && len(m.ReviewItems) == 0 {
		return false
	}
	return !isReopenSummary(m.ReviewItems)
}

func (s Store) hasOpenReview(project string, reviews []int) bool {
	for _, n := range reviews {
		if q, err := s.Request(project, n); err == nil && q.Status != Resolved {
			return true
		}
	}
	return false
}

func (s Store) findReviewListIndex(project string, messages []MainMessage, allowAcrossPerson bool) int {
	seenPerson := false
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if !m.Agent && !m.System && !m.Quiet {
			if !allowAcrossPerson {
				return -1
			}
			seenPerson = true
			continue
		}
		if !isReviewChecklistMessage(m) {
			continue
		}
		if !seenPerson || s.hasOpenReview(project, m.Reviews) {
			return i
		}
	}
	return -1
}

// mergeIncrementalReview folds a single/incremental review post into an
// existing unanswered review/checklist message in place (FEN-688).
func mergeIncrementalReview(existing *MainMessage, body string, reviews []int) bool {
	existingBody := strings.TrimSpace(existing.Body)
	anchors := slices.Clone(existing.ReviewItems)
	if len(anchors) == 0 && len(existing.Reviews) > 0 {
		anchors = append(anchors, ReviewItem{Number: existing.Reviews[0], End: len(existingBody)})
	}
	allReviews := slices.Clone(existing.Reviews)
	var added []int
	for _, n := range reviews {
		if !slices.Contains(allReviews, n) {
			allReviews = append(allReviews, n)
			added = append(added, n)
		}
	}
	mergedBody := existingBody
	if len(added) > 0 {
		if mergedBody != "" {
			mergedBody += "\n\n"
		}
		mergedBody += body
		end := len(mergedBody)
		for _, n := range added {
			if !slices.ContainsFunc(anchors, func(a ReviewItem) bool { return a.Number == n }) {
				anchors = append(anchors, ReviewItem{Number: n, End: end})
			}
		}
	} else if len(reviews) == 0 && body != "" && body != existingBody {
		mergedBody = body
	}
	if len(mergedBody) > MainMaxBody {
		return false
	}
	existing.Body = mergedBody
	existing.ReviewItems = anchors
	existing.Reviews = allReviews
	return true
}

// reviewListMovedText returns the single-line stub that replaces a previous
// review checklist after a newer one is posted at the bottom (FEN-1139).
// Allow-listed in cmd/check-english.
func (s Store) reviewListMovedText(project string, c *MainChannel, body, prevBody string) string {
	var texts []string
	if c != nil {
		for i, n := len(c.Messages)-1, 0; i >= 0 && n < 20; i-- {
			if m := c.Messages[i]; !m.Agent && !m.System {
				texts = append(texts, m.Body)
				n++
			}
		}
	}
	texts = append(texts, body, prevBody)
	if AgendaLang(texts...) == "zh" {
		return "已移到下方"
	}
	return "Moved below"
}

// PostMainReply posts an owner agent's reply, edits an existing message in
// place when Replace is set, or updates the active review checklist when
// ReplaceReviewList is set or an unanswered review checklist already exists
// (FEN-688, FEN-1139): adding a new review item posts a fresh checklist at the
// bottom and collapses the previous one, while edits without new items update
// in place silently.
func (s Store) PostMainReply(project string, r MainReply) (MainMessage, error) {
	if _, err := previewAttachments(r.Previews); err != nil {
		return MainMessage{}, err
	}
	r.Previews = s.enrichPreviews(r.Previews)
	body, anchors, reviews := r.Compose()
	if err := checkMainProject(project); err != nil {
		return MainMessage{}, err
	}
	if body == "" || len(body) > MainMaxBody || !utf8.ValidString(body) {
		return MainMessage{}, ErrInvalid
	}
	reviewReply := (len(reviews) > 0 || len(anchors) > 0) && !isReopenSummary(anchors)
	var m MainMessage
	var editedMsgs []MainMessage
	_, err := s.changeMain(project, func(c *MainChannel) error {
		now := s.now()
		targetIdx := -1
		if r.Replace > 0 {
			for i := range c.Messages {
				if c.Messages[i].ID == r.Replace {
					if !c.Messages[i].Agent || c.Messages[i].System || c.Messages[i].Quiet || c.Messages[i].Proposal != nil || c.Messages[i].Form != nil || c.Messages[i].Computer != nil {
						return ErrInvalid
					}
					targetIdx = i
					break
				}
			}
			if targetIdx < 0 {
				return ErrNotFound
			}
		} else if r.ReplaceReviewList {
			targetIdx = s.findReviewListIndex(project, c.Messages, true)
		} else if reviewReply {
			targetIdx = s.findReviewListIndex(project, c.Messages, false)
		}

		posted := false
		if targetIdx >= 0 {
			target := &c.Messages[targetIdx]
			prevReviews := slices.Clone(target.Reviews)
			hasNewItem := false
			hasNewOpen := false
			for _, n := range reviews {
				if !slices.Contains(prevReviews, n) {
					hasNewItem = true
					if q, err := s.Request(project, n); err == nil && q.Status != Resolved {
						hasNewOpen = true
					}
				}
			}

			if r.Replace == 0 && hasNewItem {
				// FEN-1139: adding a new review item posts a fresh complete
				// checklist at the bottom and collapses the previous one in place.
				newBody, newAnchors, newReviews := body, anchors, reviews
				newReplyTo := slices.Clone(r.ReplyTo)
				canMove := true
				if !r.ReplaceReviewList && len(r.Items) == 0 {
					merged := *target
					if mergeIncrementalReview(&merged, body, reviews) {
						newBody = merged.Body
						newAnchors = merged.ReviewItems
						newReviews = merged.Reviews
						newReplyTo = slices.Clone(target.ReplyTo)
						for _, id := range r.ReplyTo {
							if !slices.Contains(newReplyTo, id) {
								newReplyTo = append(newReplyTo, id)
							}
						}
					} else {
						canMove = false
					}
				}
				if canMove {
					prevBody := target.Body
					target.Body = s.reviewListMovedText(project, c, newBody, prevBody)
					target.Reviews = nil
					target.ReviewItems = nil
					target.Previews = nil
					target.Attachments = nil
					target.EditedAt = &now
					c.Revision++
					editedMsgs = append(editedMsgs, *target)

					m = MainMessage{
						Traces:      slices.Clone(r.Traces),
						ID:          c.Next,
						Author:      "owner",
						Agent:       true,
						Notify:      hasNewOpen && r.Notify,
						Body:        newBody,
						Notice:      r.Notice,
						At:          now,
						Previews:    slices.Clone(r.Previews),
						Reviews:     newReviews,
						ReplyTo:     newReplyTo,
						ReviewItems: newAnchors,
						Watchers:    slices.Clone(r.Watchers),
						Model:       r.Model,
					}
					c.Next++
					c.Messages = append(c.Messages, m)
					posted = true
				} else {
					targetIdx = -1
				}
			} else {
				if r.Replace > 0 || r.ReplaceReviewList || len(r.Items) > 0 {
					target.Body = body
					target.ReviewItems = anchors
					target.Reviews = reviews
				} else if !mergeIncrementalReview(target, body, reviews) {
					targetIdx = -1
				}
				if targetIdx >= 0 {
					target.Traces = slices.Clone(r.Traces)
					for _, id := range r.ReplyTo {
						if !slices.Contains(target.ReplyTo, id) {
							target.ReplyTo = append(target.ReplyTo, id)
						}
					}
					if r.Model != "" {
						target.Model = r.Model
					}
					target.EditedAt = &now
					if r.Previews != nil {
						target.Previews = slices.Clone(r.Previews)
					}
					c.Revision++
					if hasNewOpen && r.Notify {
						c.NotifyRev++
						target.Notify = true
						target.NotifyRev = c.NotifyRev
					}
					m = *target
					editedMsgs = append(editedMsgs, *target)
					posted = true
				}
			}
		}

		if !posted {
			if r.Notice == MainSignInNotice {
				noticed := true
				c.SignInNoticed = &noticed
			}
			m = MainMessage{Traces: slices.Clone(r.Traces), ID: c.Next, Author: "owner", Agent: true, Notify: r.Notify, Body: body, Notice: r.Notice, At: now, Previews: slices.Clone(r.Previews),
				Reviews: reviews, ReplyTo: slices.Clone(r.ReplyTo), ReviewItems: anchors, Watchers: slices.Clone(r.Watchers), Model: r.Model}
			c.Next++
			c.Messages = append(c.Messages, m)
		}
		if r.Seen > 0 && r.Seen >= c.Handled {
			c.Working = false
		}
		return nil
	})
	if err == nil && len(editedMsgs) > 0 {
		logArchive(project, s.upsertArchive(project, editedMsgs))
	}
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

// AnchorMainItems repairs review lists posted before FEN-412, once per
// channel; it returns how many messages it changed. The reply tool used to
// drop an item whose thread wasn't in review right then (the person had
// already marked it done from an earlier message), so the item's text is
// in the body with no anchor and no "✓ Done" after it. Such an item is
// found by its heading: a block (blocks are separated by a blank line, as
// Compose joins them) whose first line opens with the bold thread,
// "**KEY-n", in a message that already has anchored items. It ends where
// the next item's heading starts; the last item is left alone, since the
// text after the list can't be told from it. Only threads in review or
// done now are anchored: one back at work would show nothing anyway.
func (s Store) AnchorMainItems(project string) (int, error) {
	if c, err := s.Main(project); err != nil || c.ItemsAnchored {
		return 0, err
	}
	p, err := s.Project(project)
	if err != nil {
		// A channel left behind by a deleted project: no threads, nothing
		// to anchor (LinkMainReviews skips it the same way).
		return 0, nil
	}
	acceptable := func(n int) bool {
		q, err := s.Request(project, n)
		return err == nil && (q.Status == Review || q.Status == Resolved)
	}
	var changed []MainMessage
	_, err = s.changeMain(project, func(c *MainChannel) error {
		if c.ItemsAnchored {
			return nil
		}
		c.ItemsAnchored = true
		for i := range c.Messages {
			m := &c.Messages[i]
			if !m.Agent || len(m.ReviewItems) == 0 {
				continue
			}
			heads := itemHeads(m.Body, p.Key)
			added := false
			for k, h := range heads {
				if k+1 == len(heads) || slices.ContainsFunc(m.ReviewItems, func(it ReviewItem) bool { return it.Number == h.number }) {
					continue
				}
				if !acceptable(h.number) {
					continue
				}
				end := strings.TrimRight(m.Body[:heads[k+1].start], " \n")
				m.ReviewItems = append(m.ReviewItems, ReviewItem{Number: h.number, End: len(end)})
				if !slices.Contains(m.Reviews, h.number) {
					m.Reviews = append(m.Reviews, h.number)
				}
				added = true
			}
			if added {
				slices.SortFunc(m.ReviewItems, func(a, b ReviewItem) int { return a.End - b.End })
				changed = append(changed, *m)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if err := s.upsertArchive(project, changed); err != nil {
		return len(changed), fmt.Errorf("history records: %w", err)
	}
	return len(changed), nil
}

type itemHead struct{ start, number int }

// itemHeads finds the blocks of body that open with "**KEY-n": where each
// starts and its thread.
func itemHeads(body, key string) []itemHead {
	if key == "" {
		return nil
	}
	var out []itemHead
	for start := 0; start < len(body); {
		end := strings.Index(body[start:], "\n\n")
		if end < 0 {
			end = len(body)
		} else {
			end += start
		}
		block := strings.TrimLeft(body[start:end], "\n")
		at := start + (end - start - len(block))
		if rest, ok := strings.CutPrefix(block, "**"+key+"-"); ok {
			digits := len(rest) - len(strings.TrimLeft(rest, "0123456789"))
			if n, err := strconv.Atoi(rest[:digits]); err == nil && n > 0 {
				out = append(out, itemHead{start: at, number: n})
			}
		}
		start = end + 2
	}
	return out
}
