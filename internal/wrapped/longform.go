package wrapped

import "strings"

// The Long-form writer card is about the median length of the person's own
// typed messages to their agents, in Units (each Han, Hiragana, Katakana,
// Hangul or Thai character is 1, each other word is 1). Obvious pastes are
// left out: a message holding a code fence or running past
// LongFormMaxUnits. The card shows only when the median is strictly more
// than LongFormMedianUnits. Only counts are kept: the collectors count a
// message's units and drop its text at once.
const (
	LongFormMedianUnits = 40
	LongFormMaxUnits    = 2000
	longFormFence       = "```"
)

// Long-form writer card copy. The deck is English only, so the Chinese name
// shows as one restrained badge.
const (
	LongFormTitle     = "Long-form writer"
	LongFormTitleZH   = "\u957f\u6587\u6d3e"
	LongFormLead      = "You write in full thoughts."
	LongFormUnit      = "words or characters in a typical message."
	LongFormInsight   = "Your agents get the whole story."
	LongFormTakeaway  = "Lead with the goal, then add the details you care about."
	LongFormFootnote  = "Median of the messages you typed. Pasted text and code blocks are left out."
	longFormCardID    = "long_form"
	longFormTemplate  = "long_form_v1"
	longFormSpeakerID = "crew"
)

// typedMsg is the only thing kept about one user message for this card:
// its length in Units, or that it was an obvious paste. Skip marks a message
// with no text to measure (an image alone, say), which counts as nothing.
type typedMsg struct {
	units       int
	paste, skip bool
}

// classifyTyped measures text and returns no part of it.
func classifyTyped(text string) typedMsg {
	if strings.Contains(text, longFormFence) {
		return typedMsg{paste: true}
	}
	n := Units(text)
	switch {
	case n == 0:
		return typedMsg{skip: true}
	case n > LongFormMaxUnits:
		return typedMsg{paste: true}
	}
	return typedMsg{units: n}
}

// addTyped records one user message for the Long-form writer card.
func (s *session) addTyped(m typedMsg) {
	switch {
	case m.skip:
	case m.paste:
		s.typedPastes++
	default:
		s.typedUnits = append(s.typedUnits, m.units)
	}
}

// addTypedText counts text's units and drops the text.
func (s *session) addTypedText(text string) { s.addTyped(classifyTyped(text)) }

// LongForm is the Long-form writer card's input, counts only: the median
// length in Units of the typed messages that were kept, how many were kept,
// and how many pastes were left out.
type LongForm struct {
	MedianUnits int `json:"median_units"`
	Messages    int `json:"messages"`
	Pastes      int `json:"pastes_excluded"`
}

// computeLongForm is the median over every session's typed messages. With
// an even count the median is the lower of the two middle values, like the
// persona's talk axis. It is nil when there are no typed messages.
func computeLongForm(sessions []session) *LongForm {
	var units []int64
	pastes := 0
	for _, s := range sessions {
		pastes += s.typedPastes
		for _, u := range s.typedUnits {
			units = append(units, int64(u))
		}
	}
	if len(units) == 0 {
		return nil
	}
	return &LongForm{MedianUnits: int(median(units)), Messages: len(units), Pastes: pastes}
}

// longFormCard is the card for a typed median over LongFormMedianUnits. It
// is left out at or below it.
func longFormCard(r Report) (Card, bool) {
	lf := r.LongForm
	if lf == nil || lf.MedianUnits <= LongFormMedianUnits {
		return Card{}, false
	}
	return Card{ID: longFormCardID, Speaker: longFormSpeakerID, TemplateID: longFormTemplate,
		Lines:    []string{LongFormLead, grouped(lf.MedianUnits) + " " + LongFormUnit},
		Beat:     &Beat{ID: "long_form", Insight: LongFormInsight, Takeaway: LongFormTakeaway},
		Footnote: LongFormFootnote,
		Vars:     map[string]any{"title": LongFormTitle, "title_zh": LongFormTitleZH, "median_units": lf.MedianUnits, "messages": lf.Messages}}, true
}
