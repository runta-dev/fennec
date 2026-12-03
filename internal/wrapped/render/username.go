package render

import (
	"strings"
	"unicode/utf8"
)

// Typographic apostrophe used in share text and cover possessives (U+2019).
const yearApostrophe = "\u2019"

// Ellipsis used when a display name is truncated for the eyebrow or lede.
const nameEllipsis = "\u2026"

// Max runes kept for the cover eyebrow name and the persona lede name.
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

// PersonaWho is the dark "<Name>," span text for the persona lede, or empty
// when the user name is blank (no span rendered).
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

// applyUserName stamps the local display name onto cover and persona fields.
// The name stays in the rendered HTML only; it is never written to the JSON report.
func applyUserName(v *view, name string) {
	v.Name = name
	v.CoverLabel = CoverYearLabel(name)
	v.Persona.Who = PersonaWho(name)
	// Rebuild the lede from the user name; persona title (v.Persona.Name) is unchanged.
	v.Persona.Lead = PersonaLeadText(name)
}
