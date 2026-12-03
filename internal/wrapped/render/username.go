package render

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"fennec/internal/wrapped"
)

// Typographic apostrophe used in share text and cover possessives (U+2019).
const yearApostrophe = "\u2019"

// Ellipsis used when the cover name is truncated for the eyebrow or lede.
const nameEllipsis = "\u2026"

// Max runes kept for the cover eyebrow name and the persona ledes (the
// pre-reveal "<Name>, you are..." and the revealed "<Name>, you're the").
const (
	coverNameMax   = 16
	personaNameMax = 20
)

// CoverYearLabel is the start-card eyebrow title. Blank stays "Your year"
// (CSS uppercases it to YOUR YEAR). A name becomes a possessive year label
// with a typographic apostrophe; names ending in s/S use NAME' not NAME'S.
func CoverYearLabel(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "Your year"
	}
	name = TruncateName(name, coverNameMax)
	if endsWithS(name) {
		return name + yearApostrophe + " year"
	}
	return name + yearApostrophe + "s year"
}

// TruncateName keeps at most max runes, replacing the overflow with an
// ellipsis so one-line eyebrows and ledes never wrap.
func TruncateName(name string, max int) string {
	if max <= 0 || name == "" {
		return name
	}
	if utf8.RuneCountInString(name) <= max {
		return name
	}
	if max == 1 {
		return nameEllipsis
	}
	runes := []rune(name)
	return string(runes[:max-1]) + nameEllipsis
}

func endsWithS(name string) bool {
	r, _ := utf8.DecodeLastRuneInString(name)
	return r == 's' || r == 'S'
}

// PersonaWho is the dark "<Name>," span text for both persona ledes, or
// empty when the cover name is blank (no span rendered).
func PersonaWho(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	return TruncateName(name, personaNameMax) + ","
}

// PersonaLeadText is the gray half of the persona lede. With a user name it
// is "you're the"; without, the unchanged "You're the".
func PersonaLeadText(name string) string {
	if strings.TrimSpace(name) == "" {
		return "You're the"
	}
	return "you're the"
}

// applyUserName stamps the name typed on the cover onto cover and persona
// fields. The name stays in the rendered HTML only; it is never written to
// the JSON report.
func applyUserName(v *view, name string) {
	v.Name = name
	v.CoverLabel = CoverYearLabel(name)
	v.Persona.Who = PersonaWho(name)
	// Rebuild the lede from the user name; persona title (v.Persona.Name) is unchanged.
	v.Persona.Lead = PersonaLeadText(name)
	for i := range v.Notes.Notes {
		v.Notes.Notes[i].Text = NamedNote(name, v.Notes.Notes[i].Text)
	}
}

// NamedNote puts the cover name in front of an agent's note on this device:
// "<Name>, " and the note with its first letter lowercased. The first word
// keeps its capital when it is "I" (also I'm, I've), has more than one
// capital (AI, CLI, GitHub) or is an agent's name (Claude, Cursor, Fennec).
// A blank name leaves the note unchanged; the agent never sees the name.
func NamedNote(name, note string) string {
	name = TruncateName(strings.TrimSpace(name), personaNameMax)
	if name == "" || note == "" {
		return note
	}
	return name + ", " + lowerFirst(note)
}

func lowerFirst(s string) string {
	end := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) })
	if end < 0 {
		end = len(s)
	}
	word := s[:end]
	first, size := utf8.DecodeRuneInString(word)
	if word == "" || !unicode.IsUpper(first) || word == "I" || properWord(word) {
		return s
	}
	for _, r := range word[size:] {
		if unicode.IsUpper(r) {
			return s
		}
	}
	return string(unicode.ToLower(first)) + s[size:]
}

// properWord is an agent's or Fennec's name, which stays capitalized.
func properWord(word string) bool {
	if word == "Fennec" {
		return true
	}
	for _, agent := range wrapped.Agents {
		if f := strings.Fields(wrapped.AgentName(agent)); len(f) > 0 && f[0] == word {
			return true
		}
	}
	return false
}
