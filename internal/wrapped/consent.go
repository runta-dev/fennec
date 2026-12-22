package wrapped

import (
	"encoding/json"
)

const (
	// Title is the developer toggle, the panel entry and the consent header.
	Title = "Your Year with Agents"
	// Subtitle is the gray line under Title everywhere it appears.
	Subtitle = "Look back on how you worked with agents"

	// The desktop dialog's intro (approved wording; change a line here
	// only). IntroLine1 is bold, IntroLine2 is followed inline by the
	// collapsed Details disclosure, whose body is IntroDetails and then the
	// per-agent paths list (SourceList). The arrow flips with the disclosure.
	IntroLine1         = "Here's your year in numbers."
	IntroLine2         = "Only counts from your local history. Nothing uploaded, no model calls."
	IntroDetailsLabel  = "Details"
	IntroDetailsClosed = "▸ " + IntroDetailsLabel
	IntroDetailsOpen   = "▾ " + IntroDetailsLabel
	IntroDetails       = "Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded."

	// OpenButton and LaterButton are the consent page's buttons.
	OpenButton  = "Open my Year with Agents"
	LaterButton = "Not now"
	// GeneratingTitle is the loading-state heading.
	GeneratingTitle = "Generating locally…"
	// SuccessTitle is the success state's headline; ReopenButton reopens the
	// same page without a new run.
	SuccessTitle = "🎁 Your Year with Agents is ready. Opened in your browser."
	ReopenButton = "Open"
	// RegenerateButton starts a fully fresh run from the consent page.
	RegenerateButton = "Regenerate"
	// RetryButton is the error-state primary action.
	RetryButton = "Retry"
	// ShowLogButton reveals the Wrapped launch log.
	ShowLogButton = "Show log"
	// FallbackHint is the Terminal fallback line before the code chip.
	FallbackHint    = "Or run this in Terminal:"
	FallbackCommand = "fen year"
)

const StepFormat = "Step {n}/{total} · {name}"

// LoadingLines rotate (about every 3s) under the Generating title, keyed by stage.
var LoadingLines = map[string][]string{
	StageDetect: {
		"🔍 Sniffing around for your agent history…",
		"🔍 Counting every \"just one more fix\"…",
	},
	StageCollect: {
		"📖 Tallying tokens. This may take a while, you were busy.",
		"📖 Figuring out which agent you secretly like best…",
	},
	StageRender: {
		"🎨 Wrapping it up with a bow…",
		"🎨 Almost there, polishing the cards…",
	},
}

// LoadingSteps are the short stage names after the middot in the step line.
var LoadingSteps = map[string]string{
	StageDetect:  "Finding history",
	StageCollect: "Collecting history",
	StageRender:  "Writing your Year with Agents",
}

// IntroConsent is the terminal's consent text, built from the same constants
// as the desktop dialog's intro: IntroLine1, IntroLine2, IntroDetails, then
// one "Name: paths" line per agent from SourceList(goos). The terminal prints
// it plainly, with no Details toggle.
func IntroConsent(goos string) []string {
	out := []string{IntroLine1, IntroLine2, IntroDetails}
	for _, source := range SourceList(goos) {
		out = append(out, source.Name+": "+source.Paths)
	}
	return out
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
	Open            string              `json:"open"`
	Later           string              `json:"later"`
	Generating      string              `json:"generating"`
	Success         string              `json:"success"`
	Reopen          string              `json:"reopen"`
	Regenerate      string              `json:"regenerate"`
	Retry           string              `json:"retry"`
	ShowLog         string              `json:"show_log"`
	FallbackHint    string              `json:"fallback_hint"`
	FallbackCommand string              `json:"fallback_command"`
	LoadingLines    map[string][]string `json:"loading_lines"`
	LoadingSteps    map[string]string   `json:"loading_steps"`
	StepFormat      string              `json:"step_format"`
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
		Sources: SourceList("darwin"),
		Open:    OpenButton, Later: LaterButton,
		Generating: GeneratingTitle, Success: SuccessTitle, Reopen: ReopenButton, Regenerate: RegenerateButton,
		Retry: RetryButton, ShowLog: ShowLogButton,
		FallbackHint: FallbackHint, FallbackCommand: FallbackCommand,
		LoadingLines: lines, LoadingSteps: steps, StepFormat: StepFormat,
	}
}

// CopyScript is native/macos/UI/wrapped-copy.js: ConsentCopy as a global the
// panel reads, so the panel never carries its own copy.
func CopyScript() []byte {
	data, _ := json.MarshalIndent(ConsentCopy(), "", "  ")
	return []byte("// Generated from internal/wrapped/consent.go by TestCopyScriptMatches; do not edit.\nwindow.WRAPPED_COPY = " + string(data) + ";\n")
}
