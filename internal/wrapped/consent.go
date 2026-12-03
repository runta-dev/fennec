package wrapped

import (
	"encoding/json"
	"strings"
)

// The copy below is the single source for the CLI prompts, the panel's
// consent page (native/macos/UI/wrapped-copy.js is generated from it) and
// the ask step. Change it here only.
const (
	// Title is the developer toggle, the panel entry and the consent header.
	Title = "\U0001F381 Agents Wrapped"
	// Subtitle is the gray line under Title everywhere it appears.
	Subtitle = "Your year with your agents"

	// AskPrompt is the whole prompt sent to every asked agent. It carries no
	// stats, dates, project names or logs.
	AskPrompt = "You're writing a short note for this user's Agents Wrapped card, like signing a friend's greeting card.\n" +
		"Say how it feels to work with them, in 1-2 warm sentences (at most 120 characters).\n" +
		"Keep it general: no dates, numbers, project names, or code. Don't run tools or read files.\n" +
		"Plain text, one line, no quotes or markdown. Say \"agent\", never \"AI\"."

	// AskQuestion is the optional item's checkbox label in the panel and its
	// question line in the terminal. It carries the [y/N] default itself.
	AskQuestion = "Ask your agents to write you a note? Uses your installed agent CLIs and makes model calls. [y/N]"
	// AskCost is the last line of the optional item.
	AskCost = "Each agent uses a small amount of its own quota (a few thousand tokens)."
	// AskUnavailable is shown when the opt-in is disabled (no askable CLI).
	AskUnavailable = "No askable agent CLI found on this Mac."

	// OpenButton and LaterButton are the consent page's buttons.
	OpenButton  = "Open my Wrapped"
	LaterButton = "Not now"
	// AskButton is the declined card's button that asks again.
	AskButton = "Ask my agents"

	// GeneratingTitle is the loading-state heading.
	GeneratingTitle = "Generating…"
	// RetryButton is the error-state primary action.
	RetryButton = "Retry"
	// ShowLogButton reveals the Wrapped launch log.
	ShowLogButton = "Show log"
	// FallbackHint is the Terminal fallback line before the code chip.
	FallbackHint    = "Or run this in Terminal:"
	FallbackCommand = "fen wrapped"
)

// LoadingLines rotate under the stage label while Wrapped is generating.
var LoadingLines = []string{
	"Your agents are digging through the year…",
	"Counting your late-night sessions…",
	"Tallying tokens…",
	"Sorting the plot twists…",
	"Checking who stayed up past midnight…",
	"Warming up the yearbook page…",
}

var readConsent = []string{
	"Fen Wrapped will run on this computer to generate your Agents Wrapped. Nothing leaves this machine.",
	"It makes no model calls and uses 0 tokens.",
	"It computes counts only (sessions, messages, days, tokens where available).",
	"No session or conversation content is shown, stored, or uploaded.",
}

var askIntro = []string{
	"We'll ask up to 3 of your agents for a short note about working with you.",
	"This is the prompt we'll send:",
}

// ReadConsent is the required item: reading local logs to count.
func ReadConsent() []string { return append([]string(nil), readConsent...) }

// AskConsent is the optional item, in order: the intro lines, every line of
// AskPrompt, then AskCost.
func AskConsent() []string {
	out := append([]string(nil), askIntro...)
	out = append(out, strings.Split(AskPrompt, "\n")...)
	return append(out, AskCost)
}

// AskIntro is the optional item's lines before the prompt.
func AskIntro() []string { return append([]string(nil), askIntro...) }

// Copy is everything the panel's consent page shows, as JSON.
type Copy struct {
	Title           string   `json:"title"`
	Subtitle        string   `json:"subtitle"`
	Read            []string `json:"read"`
	AskQuestion     string   `json:"ask_question"`
	AskIntro        []string `json:"ask_intro"`
	AskPrompt       string   `json:"ask_prompt"`
	AskCost         string   `json:"ask_cost"`
	AskUnavailable  string   `json:"ask_unavailable"`
	Open            string   `json:"open"`
	Later           string   `json:"later"`
	Ask             string   `json:"ask"`
	Generating      string   `json:"generating"`
	Retry           string   `json:"retry"`
	ShowLog         string   `json:"show_log"`
	FallbackHint    string   `json:"fallback_hint"`
	FallbackCommand string   `json:"fallback_command"`
	LoadingLines    []string `json:"loading_lines"`
}

// ConsentCopy is the shared copy for the UI.
func ConsentCopy() Copy {
	return Copy{
		Title: Title, Subtitle: Subtitle, Read: ReadConsent(), AskQuestion: AskQuestion, AskIntro: AskIntro(),
		AskPrompt: AskPrompt, AskCost: AskCost, AskUnavailable: AskUnavailable,
		Open: OpenButton, Later: LaterButton, Ask: AskButton,
		Generating: GeneratingTitle, Retry: RetryButton, ShowLog: ShowLogButton,
		FallbackHint: FallbackHint, FallbackCommand: FallbackCommand,
		LoadingLines: append([]string(nil), LoadingLines...),
	}
}

// CopyScript is native/macos/UI/wrapped-copy.js: ConsentCopy as a global the
// panel reads, so the panel never carries its own copy.
func CopyScript() []byte {
	data, _ := json.MarshalIndent(ConsentCopy(), "", "  ")
	return []byte("// Generated from internal/wrapped/consent.go by TestCopyScriptMatches; do not edit.\nwindow.WRAPPED_COPY = " + string(data) + ";\n")
}
