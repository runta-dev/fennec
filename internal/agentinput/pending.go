// Package agentinput detects unsubmitted TUI drafts from an agent's screen
// text: a pasted placeholder still in the input box, or a Cursor follow-ups
// queue. It never returns the draft body, only the placeholder/label.
package agentinput

import (
	"regexp"
	"unicode/utf8"
)

const previewLimit = 80

// pastedDraft matches the placeholder a TUI composer shows for a collapsed
// paste that was typed but not submitted: Cursor "[Pasted text #1 +35 lines]",
// Claude Code "[Pasted text #1 +35 lines]", Codex "[Pasted Content 1234 chars]".
var pastedDraft = regexp.MustCompile(`\[Pasted (?:text|Content)[^\]\n]{0,40}\]`)

// Cursor's CLI shows what it has not taken yet in a "follow-ups" box above its
// input: a draft typed while it works is queued there, not submitted.
var (
	queuedFollowUps = regexp.MustCompile(`┌─ follow-ups ─`)
	queueEnterHint  = regexp.MustCompile(`enter (steer|send now|interrupt and send)\b`)
	// startScreen is what Cursor shows while nothing has been submitted: the
	// empty chat's input hint, its sign-in welcome art, or the sign-in notices.
	startScreen = regexp.MustCompile(`Plan, search, build anything|░█▀▀░█░█░█▀▄░█▀▀░█▀█░█▀▄|Signing in with the browser|Login failed or timed out`)
	// busyHint is the hint Cursor's input bar shows while it generates. It is
	// drawn only while the input box is empty.
	busyHint = regexp.MustCompile(`ctrl\+c to stop`)
	// inputRow is Cursor's input row, drawn with the "→ " prompt.
	inputRow = regexp.MustCompile(`(?m)^[ \t]*→ `)
)

// draftArea is the part of the screen where a placeholder is an unsubmitted
// draft. Cursor shows a submitted paste in its transcript under the same
// placeholder, so with an input row on screen only that row and the rows
// after it count. Without a "→ " row (other agents' composers) it is the
// whole screen.
func draftArea(text string) string {
	rows := inputRow.FindAllStringIndex(text, -1)
	if len(rows) == 0 {
		return text
	}
	return text[rows[len(rows)-1][0]:]
}

// Kind names a waiting prompt on the screen.
const (
	KindPasted = "pasted"
	KindQueued = "queued"
)

// State is what the screen says about a typed prompt. Preview is only the
// placeholder or follow-ups label (never the draft body), capped at 80 runes.
type State struct {
	Pending     bool
	Kind        string // KindPasted or KindQueued when Pending
	Preview     string
	Placeholder bool
	Queued      bool
	// Enter is true when a queued follow-ups footer says Enter sends the
	// prompt into the turn (not when it would interrupt the agent).
	Enter bool
	// Fresh is an empty chat or sign-in screen (nothing submitted yet).
	Fresh bool
	// Busy: Cursor is generating with an empty input box. A pasted
	// placeholder on screen then is a follow-ups row or a transcript message
	// (Cursor shows a submitted paste under its placeholder), not a draft.
	// An idle Cursor is told apart by where the placeholder is: see draftArea.
	Busy bool
}

// Detect inspects screen text from terminal.read / sessions.read. An empty
// string is a clean, readable screen (nothing pending), not "unreadable".
func Detect(text string) State {
	busy := busyHint.MatchString(text)
	draft := draftArea(text)
	state := State{
		Placeholder: !busy && pastedDraft.MatchString(draft),
		Queued:      queuedFollowUps.MatchString(text),
		Fresh:       startScreen.MatchString(text),
		Busy:        busy,
	}
	if hint := queueEnterHint.FindStringSubmatch(text); hint != nil {
		state.Enter = hint[1] != "interrupt and send"
	}
	switch {
	case state.Placeholder:
		state.Pending = true
		state.Kind = KindPasted
		state.Preview = clip(pastedDraft.FindString(draft), previewLimit)
	case state.Queued:
		state.Pending = true
		state.Kind = KindQueued
		state.Preview = clip(queuedFollowUps.FindString(text), previewLimit)
	}
	return state
}

func clip(s string, max int) string {
	if max <= 0 || s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}
