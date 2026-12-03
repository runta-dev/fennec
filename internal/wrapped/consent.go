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
	// stats, dates, project names or logs. Keep this the no-name default so
	// consent copy and the panel stay generic.
	AskPrompt = "You're writing a short note for this user's Agents Wrapped card, like signing a friend's greeting card.\n" +
		"Say how it feels to work with them, in 1-2 warm sentences (at most 120 characters).\n" +
		"Keep it general: no dates, numbers, project names, or code. Don't run tools or read files.\n" +
		"Plain text, one line, no quotes or markdown. Say \"agent\", never \"AI\"."

	// AskQuestion is the optional item's question line in the terminal (`fen
	// wrapped`), with the [y/N] default itself. The desktop dialog uses AskLabel.
	AskQuestion = "Ask your agents to write you a note? Uses your installed agent CLIs and makes model calls. [y/N]"
	// AskCost is the last line of the terminal's optional item.
	AskCost = "Each agent uses a small amount of its own quota (a few thousand tokens)."
	// AskLabel, AskSub, PromptClosed and PromptOpen are the desktop dialog's
	// opt-in: a short checkbox label, one muted line and a disclosure for the
	// prompt. AskQuestion and AskCost stay for the terminal flow only.
	AskLabel     = "Ask up to 3 of your agents for a short note about you"
	AskSub       = "Uses their own quota (a few thousand tokens)."
	PromptClosed = "▸ See the prompt"
	PromptOpen   = "▾ See the prompt"

	// The desktop dialog's intro (Ke-approved wording; change a line here
	// only). IntroLine1 is bold, IntroLine2 is followed inline by the
	// collapsed Details disclosure, whose body is IntroDetails and then the
	// per-agent paths list (SourceList). The arrow flips with the disclosure.
	IntroLine1         = "See your year with your agents."
	IntroLine2         = "Only counts from your local history. Nothing uploaded, no model calls."
	IntroDetailsLabel  = "Details"
	IntroDetailsClosed = "▸ " + IntroDetailsLabel
	IntroDetailsOpen   = "▾ " + IntroDetailsLabel
	IntroDetails       = "Only stats are used to build your Wrapped: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded."

	// OpenButton and LaterButton are the consent page's buttons.
	OpenButton  = "Open my Wrapped"
	LaterButton = "Not now"
	// AskButton is the declined card's button that asks again.
	AskButton = "Ask my agents"

	// GeneratingTitle is the loading-state heading.
	GeneratingTitle = "Generating…"
	// SuccessTitle is the success state's headline; OpenAgainButton reopens the
	// same page without a new run; DoneButton closes the dialog.
	SuccessTitle    = "Your Wrapped is ready — opened in your browser"
	OpenAgainButton = "Open again"
	DoneButton      = "Done"
	// RegenerateButton starts a fully fresh run from the consent page.
	RegenerateButton = "Regenerate"
	// RetryButton is the error-state primary action.
	RetryButton = "Retry"
	// ShowLogButton reveals the Wrapped launch log.
	ShowLogButton = "Show log"
	// FallbackHint is the Terminal fallback line before the code chip.
	FallbackHint    = "Or run this in Terminal:"
	FallbackCommand = "fen wrapped"
)

// AgentToken stands for the display name of the agent being asked inside
// loading lines; AgentFallback replaces it when the name is unknown.
const (
	AgentToken    = "{agent}"
	AgentFallback = "Your agent"
)

// StepFormat is the small line under the loading copy. {n} is the current
// step, {total} is 4 with the ask opt-in and 3 without (detect, collect,
// [ask], write), {name} is the stage's LoadingSteps entry.
const StepFormat = "Step {n}/{total} · {name}"

// LoadingLines rotate (about every 3s) under the Generating title, keyed by the
// current stage: StageDetect, StageCollect, StageAsk, StageRender. The open
// stage shows the StageRender lines. The ask lines carry AgentToken.
var LoadingLines = map[string][]string{
	StageDetect: {
		"Sniffing around for your agent history…",
		"Counting every \"just one more fix\"…",
	},
	StageCollect: {
		"Tallying tokens. This may take a while, you were busy.",
		"Figuring out which agent you secretly like best…",
	},
	StageAsk: {
		"Asking your agents what they really think of you…",
		AgentToken + " is choosing its words carefully…",
	},
	StageRender: {
		"Wrapping it up with a bow…",
		"Almost there, polishing the cards…",
	},
}

// LoadingSteps are the short stage names after the middot in the step line.
var LoadingSteps = map[string]string{
	StageDetect:  "Finding history",
	StageCollect: "Collecting history",
	StageAsk:     "Asking agents",
	StageRender:  "Writing your Wrapped",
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

// AskNameMax caps how much of a display name AskPromptFor sends.
const AskNameMax = 40

// AskPromptFor returns AskPrompt, or a named variant that asks the agent to
// address the user by name. Blank or whitespace name returns AskPrompt.
// The named prompt keeps AskPrompt's first line so isAskPrompt still matches,
// and still carries no stats, dates, project names, or logs.
func AskPromptFor(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return AskPrompt
	}
	if r := []rune(name); len(r) > AskNameMax {
		name = string(r[:AskNameMax])
	}
	lines := strings.Split(AskPrompt, "\n")
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[0], "Address them as "+name+".")
	return strings.Join(append(out, lines[1:]...), "\n")
}

// Copy is everything the panel's consent page shows, as JSON.
type Copy struct {
	Title           string              `json:"title"`
	Subtitle        string              `json:"subtitle"`
	IntroLine1      string              `json:"intro_line1"`
	IntroLine2      string              `json:"intro_line2"`
	DetailsClosed   string              `json:"details_closed"`
	DetailsOpen     string              `json:"details_open"`
	Details         string              `json:"details"`
	Sources         []SourcePaths       `json:"sources"`
	AskLabel        string              `json:"ask_label"`
	AskSub          string              `json:"ask_sub"`
	PromptClosed    string              `json:"prompt_closed"`
	PromptOpen      string              `json:"prompt_open"`
	AskPrompt       string              `json:"ask_prompt"`
	Open            string              `json:"open"`
	Later           string              `json:"later"`
	Ask             string              `json:"ask"`
	Generating      string              `json:"generating"`
	Success         string              `json:"success"`
	OpenAgain       string              `json:"open_again"`
	Done            string              `json:"done"`
	Regenerate      string              `json:"regenerate"`
	Retry           string              `json:"retry"`
	ShowLog         string              `json:"show_log"`
	FallbackHint    string              `json:"fallback_hint"`
	FallbackCommand string              `json:"fallback_command"`
	LoadingLines    map[string][]string `json:"loading_lines"`
	LoadingSteps    map[string]string   `json:"loading_steps"`
	StepFormat      string              `json:"step_format"`
	AgentToken      string              `json:"agent_token"`
	AgentFallback   string              `json:"agent_fallback"`
}

// ConsentCopy is the shared copy for the UI.
func ConsentCopy() Copy {
	lines := make(map[string][]string, len(LoadingLines))
	for stage, l := range LoadingLines {
		lines[stage] = append([]string(nil), l...)
	}
	steps := make(map[string]string, len(LoadingSteps))
	for stage, name := range LoadingSteps {
		steps[stage] = name
	}
	return Copy{
		Title: Title, Subtitle: Subtitle,
		IntroLine1: IntroLine1, IntroLine2: IntroLine2, DetailsClosed: IntroDetailsClosed, DetailsOpen: IntroDetailsOpen, Details: IntroDetails,
		Sources:  SourceList("darwin"),
		AskLabel: AskLabel, AskSub: AskSub, PromptClosed: PromptClosed, PromptOpen: PromptOpen,
		AskPrompt: AskPrompt,
		Open:      OpenButton, Later: LaterButton, Ask: AskButton,
		Generating: GeneratingTitle, Success: SuccessTitle, OpenAgain: OpenAgainButton, Done: DoneButton, Regenerate: RegenerateButton,
		Retry: RetryButton, ShowLog: ShowLogButton,
		FallbackHint: FallbackHint, FallbackCommand: FallbackCommand,
		LoadingLines: lines, LoadingSteps: steps, StepFormat: StepFormat,
		AgentToken: AgentToken, AgentFallback: AgentFallback,
	}
}

// CopyScript is native/macos/UI/wrapped-copy.js: ConsentCopy as a global the
// panel reads, so the panel never carries its own copy.
func CopyScript() []byte {
	data, _ := json.MarshalIndent(ConsentCopy(), "", "  ")
	return []byte("// Generated from internal/wrapped/consent.go by TestCopyScriptMatches; do not edit.\nwindow.WRAPPED_COPY = " + string(data) + ";\n")
}
