package wrapped

import (
	"fmt"
	"math"
	"strings"
)

// The tokens card compares the agents' tokens with things people know,
// picked by size at render time. All sizes are rough estimates, for fun,
// not measurements.

// TokenRef is something to measure tokens against. Title, when set, is the
// book or work title inside Label to italicize in comparison copy.
type TokenRef struct {
	ID, Label, Tagline string
	Tokens             float64 // approximate size in tokens
	Title              string
}

// TokenRefs is smallest first; every size is approximate.
var TokenRefs = []TokenRef{
	// left-pad: the eleven-line npm package, about 100 tokens (a joke).
	{ID: "left_pad", Label: "left-pad", Tagline: "Small but mighty, like the package that once broke the internet.", Tokens: 100},
	// The Bee Movie script: about 9,000 words, so about 12,000 tokens.
	{ID: "bee_movie", Label: "the Bee Movie script", Tagline: "According to all known laws of aviation, your agents should not read this much.", Tokens: 12_000, Title: "Bee Movie"},
	// One full 200k-token context window.
	{ID: "context_window", Label: "a full 200k context window", Tagline: "Your agents filled their whole heads, again and again.", Tokens: 200_000},
	// The nine Star Wars saga scripts: about 270,000 tokens.
	{ID: "star_wars", Label: "the nine Star Wars saga scripts", Tagline: "A long time ago, in a terminal far, far away.", Tokens: 270_000, Title: "Star Wars"},
	// A floppy disk: 1.44 MB at about 4 bytes a token, about 360,000 tokens.
	{ID: "floppy", Label: "a floppy disk", Tagline: "That's a lot of save icons.", Tokens: 360_000},
	// The complete works of Shakespeare: about 885,000 words, about 1.19 million tokens.
	{ID: "shakespeare", Label: "the complete works of Shakespeare", Tagline: "All the world's a stage, and your agents are the players.", Tokens: 1_190_000},
	// Apollo 11 flight software: about 145,000 lines at about 10 tokens a
	// line, about 1.5 million tokens.
	{ID: "apollo", Label: "Apollo 11 flight software", Tagline: "One small prompt for you, one giant leap for your agents.", Tokens: 1_500_000},
	// The Encyclopaedia Britannica, last print edition (2010): 32 volumes,
	// about 44 million words, about 59 million tokens.
	{ID: "britannica", Label: "the Encyclopaedia Britannica", Tagline: "All 32 volumes, cover to cover.", Tokens: 59_000_000, Title: "Encyclopaedia Britannica"},
	// The Linux kernel source: about 40 million lines (2025) at about 10
	// tokens a line, about 400 million tokens.
	{ID: "linux_kernel", Label: "the Linux kernel source", Tagline: "Decades of patches, in one sitting.", Tokens: 400_000_000},
	// English Wikipedia: over 5 billion words (2025), about 6.7 billion tokens.
	{ID: "wikipedia", Label: "all of English Wikipedia", Tagline: "Every article, citations included.", Tokens: 6_700_000_000},
}

// Landmark is something tall to stack printed tokens against, with its
// approximate height.
type Landmark struct {
	Singular, Plural string
	Meters           float64
}

// Landmarks is shortest first; every height is approximate.
var Landmarks = []Landmark{
	{"coffee mug", "coffee mugs", 0.10},
	{"cat", "cats", 0.25},
	{"person", "people", 1.7},
	{"giraffe", "giraffes", 5},
	{"Statue of Liberty", "Statues of Liberty", 93},
	{"Eiffel Tower", "Eiffel Towers", 330},
	{"Burj Khalifa", "Burj Khalifas", 828},
}

const (
	// PaperMetersPerMillion: a million tokens printed is about 20 cm of paper.
	PaperMetersPerMillion = 0.20
	// MinTimes is the smallest multiple a reference or landmark is picked at.
	MinTimes = 2
	// MinShownTimes: below this even the smallest reference is not shown.
	MinShownTimes = 0.1
)

// Multiple rounds a "times" figure: one decimal under ten (".0" dropped),
// whole numbers above, grouped past a thousand.
func Multiple(k float64) string {
	if k < 9.95 {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", k), ".0")
	}
	return grouped(int(math.Round(k)))
}

// PickTokenRef is the largest reference the tokens fill MinTimes times,
// so bigger years climb past Apollo 11 to the Britannica, the Linux kernel
// and Wikipedia; below every reference the smallest. ok is
// false when even the smallest would round below MinShownTimes.
func PickTokenRef(tokens int64) (TokenRef, float64, bool) {
	for i := len(TokenRefs) - 1; i >= 0; i-- {
		if k := float64(tokens) / TokenRefs[i].Tokens; k >= MinTimes {
			return TokenRefs[i], k, true
		}
	}
	k := float64(tokens) / TokenRefs[0].Tokens
	return TokenRefs[0], k, k >= MinShownTimes
}

// StackMeters is tokens printed out, in meters.
func StackMeters(tokens int64) float64 { return float64(tokens) / 1e6 * PaperMetersPerMillion }

// PickLandmark is the tallest landmark the stack reaches MinTimes times;
// ok is false when even the coffee mug is not reached twice.
func PickLandmark(meters float64) (Landmark, float64, bool) {
	for i := len(Landmarks) - 1; i >= 0; i-- {
		if k := meters / Landmarks[i].Meters; k >= MinTimes {
			return Landmarks[i], k, true
		}
	}
	return Landmark{}, 0, false
}

// TokenEquation is "50,000,000 tokens ≈ Apollo 11 flight software × 33",
// with "≥" in front when atLeast (some agent's tokens are not tracked).
func TokenEquation(tokens int64, atLeast bool) (Equation, TokenRef, bool) {
	ref, k, ok := PickTokenRef(tokens)
	if !ok {
		return Equation{}, ref, false
	}
	left := grouped(int(tokens)) + " tokens"
	if atLeast {
		left = "\u2265 " + left
	}
	return Equation{left, "\u2248", ref.Label + " \u00d7 " + Multiple(k)}, ref, true
}

// StackLine is "Printed out, that's a stack about 12 giraffes tall.", or ""
// when the stack is under two coffee mugs.
func StackLine(tokens int64) string {
	l, k, ok := PickLandmark(StackMeters(tokens))
	if !ok {
		return ""
	}
	return "Printed out, that's a stack about " + Multiple(k) + " " + l.Plural + " tall."
}
