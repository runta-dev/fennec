package wrapped

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// Exclude sessions created by earlier versions from activity counts.
	AskTempDirPrefix     = "fen-wrapped-ask-"
	AskPromptMarker      = "[fen-wrapped-ask]"
	historicalNotePrefix = "you're writing a short note for this user's year with agents"

	MaxAskAgents = 3

	// MaxAgentQuoteRunes bounds an agent's note on the card.
	MaxAgentQuoteRunes = 120

	// AllSkippedHeadline and AllSkippedSubline are the greeting card when the
	// agents were asked and none returned a note. Plain apostrophes.
	AllSkippedHeadline = "Your agents are warming up their pens."
	AllSkippedSubline  = "One quick step and they'll leave you a note."

	// NotesHeadline heads the greeting card when it holds notes.
	NotesHeadline = "Your agents signed your card."
)

// AgentQuote is one agent's note on the greeting card.
type AgentQuote struct {
	Agent string `json:"agent"`
	Line  string `json:"line"`
}

// Skip reasons an asked agent can end with. The terminal and app log record
// the redacted detail; the card shows SkipHintRows / FriendlySkip.
const (
	SkipNotFound         = "not_found"
	SkipNotSignedIn      = "not_signed_in"
	SkipBrokenInstall    = "broken_install"
	SkipRateLimited      = "rate_limited"
	SkipModelUnavailable = "model_unavailable"
	SkipNetwork          = "network"
	SkipTimeout          = "timeout"
	SkipCLITooOld        = "cli_too_old"
	SkipEmpty            = "empty"
	SkipRejected         = "rejected"
	SkipFailed           = "failed"
)

// AskSkip is an asked agent that returned no usable note.
type AskSkip struct {
	Agent  string `json:"agent"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

// AgentName is the short name the cards and skip reasons use: Claude, not
// Claude Code.
func AgentName(agent string) string { return displayNames[agent] }

// SkipBrokenInstallLabel names the broken-install message for an agent row,
// e.g. "Codex install is broken, reinstall it".
func SkipBrokenInstallLabel(agent string) string {
	name := AgentName(agent)
	if name == "" {
		name = strings.TrimSpace(agent)
	}
	if name == "" {
		return "Install is broken, reinstall it"
	}
	return name + " install is broken, reinstall it"
}

// AskLoginCommand is the vendor login argv the card can show, built from the
// same BinaryName + NativeLoginCommand args as setup.native_login.go.
// "" when the agent has no login subcommand in that table (Pi today).
func AskLoginCommand(agent string) string {
	bin := agent
	if agent == "cursor" {
		bin = "cursor-agent"
	}
	args := map[string][]string{
		"codex":  {"login", "--device-auth"},
		"claude": {"auth", "login", "--claudeai"},
		"cursor": {"login"},
		"kimi":   {"login"},
		"grok":   {"login", "--device-auth"},
	}[agent]
	if len(args) == 0 {
		return ""
	}
	return bin + " " + strings.Join(args, " ")
}

// FriendlySkip is the card's wording for a skip: no paths, stderr or tokens.
// Only CLIs that were present but failed get actionable hints; missing CLIs
// are not asked and never reach the footnote.
func FriendlySkip(s AskSkip) string {
	name := AgentName(s.Agent)
	if name == "" {
		name = "An agent"
	}
	switch s.Reason {
	case SkipNotFound:
		return name + " isn't installed here"
	case SkipNotSignedIn:
		if cmd := AskLoginCommand(s.Agent); cmd != "" {
			return name + " isn't signed in, try `" + cmd + "`"
		}
		return "sign in to " + name
	case SkipBrokenInstall:
		return SkipBrokenInstallLabel(s.Agent)
	case SkipRateLimited:
		return name + " is rate limited or out of quota, rerun"
	case SkipModelUnavailable:
		return name + "'s model is unavailable, rerun"
	case SkipNetwork:
		return name + " hit a network error, rerun"
	case SkipTimeout:
		return name + " timed out, rerun"
	case SkipCLITooOld:
		return name + " CLI is too old, update it"
	case SkipEmpty:
		return name + " had nothing to say, rerun"
	case SkipRejected:
		return name + "'s note didn't fit the card, rerun"
	case SkipFailed:
		if detail := SanitizeSkipDetail(s.Detail); detail != "" {
			return name + ": " + detail + ", rerun"
		}
	}
	return name + " couldn't answer, rerun"
}

// skipRerunHint closes every skip footnote (CLI plain text; keeps backticks).
const skipRerunHint = "Then rerun `fen year`."

// SkipDesktopHint closes the skip rows on the page the desktop app opens:
// the person signs in, then comes back to the Wrapped UI. It never tells them
// to run the CLI.
const SkipDesktopHint = "Then come back and click Regenerate."

// SkipRerunCommand is the fen year argv shown as a <code> chip on the HTML
// greeting card. No backticks: the template wraps it in <code>.
const SkipRerunCommand = "fen year"

// SkipFootnote joins the friendly reasons with " · ", then adds the rerun line:
// "Cursor isn't signed in, try `cursor-agent login` · Codex timed out, rerun. Then rerun `fen year`."
// HTML cards use SkipHintRows instead; this string stays for the CLI.
func SkipFootnote(skips []AskSkip) string {
	var parts []string
	for _, s := range skips {
		parts = append(parts, FriendlySkip(s))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " \u00b7 ") + ". " + skipRerunHint
}

// SkipErrorLabel is the short plain error on one HTML skip row.
func SkipErrorLabel(reason string) string {
	switch reason {
	case SkipNotSignedIn:
		return "Not signed in"
	case SkipBrokenInstall:
		return "Install is broken, reinstall it"
	case SkipRateLimited:
		return "Rate limited or out of quota"
	case SkipModelUnavailable:
		return "Model unavailable"
	case SkipNetwork:
		return "Network error"
	case SkipTimeout:
		return "Timed out"
	case SkipCLITooOld:
		return "CLI too old, update it"
	case SkipNotFound:
		return "CLI not found"
	case SkipEmpty:
		return "Nothing to say"
	case SkipRejected:
		return "Note didn't fit"
	default:
		return "Couldn't answer"
	}
}

func skipRowError(s AskSkip) string {
	switch s.Reason {
	case SkipBrokenInstall:
		return SkipBrokenInstallLabel(s.Agent)
	case SkipFailed:
		if detail := SanitizeSkipDetail(s.Detail); detail != "" {
			return detail
		}
	}
	return SkipErrorLabel(s.Reason)
}

// SkipAction is what the HTML row shows after the error: a real login argv
// (chip=true) from AskLoginCommand, plain "sign in" when that is empty,
// empty when the error label already carries the action, or plain "rerun"
// for every other reason. Invents no argv.
func SkipAction(s AskSkip) (action string, chip bool) {
	switch s.Reason {
	case SkipNotSignedIn:
		if cmd := AskLoginCommand(s.Agent); cmd != "" {
			return cmd, true
		}
		return "sign in", false
	case SkipBrokenInstall, SkipCLITooOld:
		return "", false
	default:
		return "rerun", false
	}
}

// SkipHintRow is one failed agent's row on the HTML greeting card.
type SkipHintRow struct {
	Agent  string // agent id for the icon
	Error  string // skipRowError
	Action string // command, "sign in", "rerun", or ""
	Chip   bool   // true when Action is a <code> command
}

// SkipHintRows builds one row per AskSkip for the HTML path. Order matches
// skips. Empty when there are no skips.
func SkipHintRows(skips []AskSkip) []SkipHintRow {
	if len(skips) == 0 {
		return nil
	}
	out := make([]SkipHintRow, 0, len(skips))
	for _, s := range skips {
		action, chip := SkipAction(s)
		out = append(out, SkipHintRow{
			Agent:  s.Agent,
			Error:  skipRowError(s),
			Action: action,
			Chip:   chip,
		})
	}
	return out
}

const maxSkipDetailChars = 80

var (
	skipSecretRe     = regexp.MustCompile(`(?i)(bearer\s+\S+|(api[_-]?key|access[_-]?key|token|secret|password|cookie|authorization|session)["']?\s*[=:]\s*(bearer\s+|basic\s+)?\S+|sk[-_][a-z0-9_-]{8,}|gh[pousr]_[a-z0-9]{8,}|github_pat_[a-z0-9_]{8,}|xox[baprs]-[a-z0-9-]{8,}|AKIA[0-9A-Z]{16}|eyJ[a-z0-9_-]{10,}(\.[a-z0-9_-]+)*|[a-z0-9_-]{32,})`)
	skipHomeRe       = regexp.MustCompile(`(?i)(/Users/|/home/|/root\b|~/|[a-z]:\\Users\\)\S*`)
	skipInlineJSONRe = regexp.MustCompile(`(\{[^}]*"[^"]+"\s*:.*|\[[^\]]*\{.*)`)
	askPromptClauses = []string{
		strings.ToLower(AskPromptMarker),
		historicalNotePrefix,
		"like signing a friend's greeting card",
		"say how it feels to work with them",
		"keep it general: no dates, numbers, project names",
		"plain text, one line, no quotes or markdown",
	}
)

func firstNonEmptySkipLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func stripAskPromptText(s string) string {
	lower := strings.ToLower(s)
	cut := len(s)
	for _, clause := range askPromptClauses {
		if idx := strings.Index(lower, clause); idx >= 0 && idx < cut {
			cut = idx
		}
	}
	if cut < len(s) {
		s = strings.TrimRight(s[:cut], " :;,-\"'")
	}
	return s
}

// RedactSkipLine keeps a single error line safe for logs and terminals:
// no tokens, cookies, bearer values, API keys, long secret-like strings,
// home paths, or prompt text.
func RedactSkipLine(s string) string {
	s = firstNonEmptySkipLine(s)
	if s == "" {
		return ""
	}
	s = stripAskPromptText(s)
	s = skipSecretRe.ReplaceAllString(s, "[redacted]")
	s = skipHomeRe.ReplaceAllString(s, "[path]")
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 160 {
		s = string([]rune(s)[:157]) + "..."
	}
	return s
}

// SanitizeSkipDetail turns an unclassified first error line into a short,
// English-only fallback label for the card (<= 80 chars). Returns "" when
// the line is raw JSON, non-English, or leaves no safe text after redaction.
func SanitizeSkipDetail(s string) string {
	s = firstNonEmptySkipLine(s)
	if s == "" || strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		return ""
	}
	s = skipInlineJSONRe.ReplaceAllString(s, "")
	s = stripAskPromptText(s)
	s = skipSecretRe.ReplaceAllString(s, "[redacted]")
	s = skipHomeRe.ReplaceAllString(s, "[path]")

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsLetter(r) && r > 0x7f {
			return ""
		}
		switch r {
		case '\u2018', '\u2019':
			b.WriteByte('\'')
		case '\u201c', '\u201d':
			b.WriteByte('"')
		case '\u2013', '\u2014':
			b.WriteByte(' ')
		default:
			if r >= 0x20 && r <= 0x7e {
				b.WriteRune(r)
			} else if unicode.IsSpace(r) {
				b.WriteByte(' ')
			}
		}
	}
	s = strings.Join(strings.Fields(b.String()), " ")
	s = strings.TrimRight(s, " :;,-")
	if s == "" || !hasMeaningfulSkipWords(s) {
		return ""
	}
	if len(s) > maxSkipDetailChars {
		s = strings.TrimRight(s[:maxSkipDetailChars-3], " :;,-") + "..."
	}
	return s
}

func hasMeaningfulSkipWords(s string) bool {
	stripped := strings.ReplaceAll(s, "[redacted]", " ")
	stripped = strings.ReplaceAll(stripped, "[path]", " ")
	for _, tok := range strings.FieldsFunc(stripped, func(r rune) bool { return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) }) {
		switch strings.ToLower(tok) {
		case "", "error", "err", "failed", "at", "in":
			continue
		default:
			return true
		}
	}
	return false
}

var (
	askDigitRe    = regexp.MustCompile(`\d`)
	askAIRe       = regexp.MustCompile(`\bAI\b`)
	askPathRe     = regexp.MustCompile(`[\w.-]+/[\w.-]+|~/|\\`)
	askDateWordRe = regexp.MustCompile(`(?i)\b(january|february|march|april|june|july|august|september|october|november|december|monday|tuesday|wednesday|thursday|friday|saturday|sunday|yesterday|tomorrow)\b`)
	askCountRe    = regexp.MustCompile(`(?i)\b(one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|twenty|thirty|forty|fifty|hundred|thousand|million|billion|dozens?)\s+(sessions?|messages?|prompts?|days?|hours?|minutes?|tokens?|commits?|projects?|times|weeks?|months?|lines?|files?)\b`)
	askMarkdownRe = regexp.MustCompile("[*_`#>\\[\\]]")
)

// RejectAskCandidate reports whether a cleaned note must be dropped as a
// safety net: digits, dates, counts, paths or project names, or "AI".
func RejectAskCandidate(line string, projectNames []string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return true
	}
	if askDigitRe.MatchString(line) || askDateWordRe.MatchString(line) || askCountRe.MatchString(line) ||
		askAIRe.MatchString(line) || askPathRe.MatchString(line) {
		return true
	}
	lower := strings.ToLower(line)
	for _, name := range projectNames {
		if name = strings.TrimSpace(name); name != "" && strings.Contains(lower, strings.ToLower(name)) {
			return true
		}
	}
	return false
}

// ProjectNamesForAsk is the plaintext project labels a note must not
// carry. Session project keys are hashed, so there are none today; the
// hook stays so a future plaintext label is filtered without new code.
func ProjectNamesForAsk(Report) []string { return nil }

// CleanAgentQuote turns one line of an agent's reply into a card note: one
// line, markdown and quotes stripped, at most MaxAgentQuoteRunes runes cut
// at a word boundary. "" when nothing is left.
func CleanAgentQuote(line string) string {
	line = strings.ReplaceAll(line, "\r", " ")
	line = strings.ReplaceAll(line, "\n", " ")
	line = askMarkdownRe.ReplaceAllString(line, "")
	line = strings.Map(func(r rune) rune {
		switch r {
		case '"', '\u201c', '\u201d', '\u201e', '\u00ab', '\u00bb':
			return -1
		}
		return r
	}, line)
	line = strings.Join(strings.Fields(line), " ")
	line = strings.TrimLeftFunc(line, func(r rune) bool {
		return r == '-' || r == '\u2022' || r == '\'' || r == '\u2018' || unicode.IsSpace(r)
	})
	line = strings.TrimRightFunc(line, func(r rune) bool { return r == '\'' || r == '\u2019' || unicode.IsSpace(r) })
	return TruncateQuote(line, MaxAgentQuoteRunes)
}

// TruncateQuote cuts s to at most n runes at a word boundary, ending in an
// ellipsis when anything was cut.
func TruncateQuote(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	cut := string(runes[:n-1])
	if sp := strings.LastIndexByte(cut, ' '); sp > 0 {
		cut = cut[:sp]
	}
	return strings.TrimRight(cut, " ,;:-\u2013\u2014") + "\u2026"
}

// QuoteFromReply walks the first three non-empty lines of an agent's stdout
// and returns the first that survives cleaning and the specifics filter.
// rejected is true when there were lines but every one was dropped.
func QuoteFromReply(raw string, projectNames []string) (line string, rejected bool) {
	seen := 0
	for _, l := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		c := CleanAgentQuote(l)
		if c == "" {
			continue
		}
		if seen++; seen > 3 {
			break
		}
		if !RejectAskCandidate(c, projectNames) {
			return c, false
		}
	}
	return "", seen > 0
}

// ApplyAskResults records an ask that ran, with up to MaxAskAgents notes
// and the agents that returned none, and refreshes only the greeting card:
// the other cards and every number stay as computed.
func (r *Report) ApplyAskResults(quotes []AgentQuote, skips []AskSkip) {
	r.AskAsked = true
	r.AgentQuotes, r.AskSkipped = nil, nil
	seen := map[string]bool{}
	for _, q := range quotes {
		if len(r.AgentQuotes) >= MaxAskAgents {
			break
		}
		if !containsAgent(q.Agent) || seen[q.Agent] {
			continue
		}
		line, _ := QuoteFromReply(q.Line, ProjectNamesForAsk(*r))
		if line == "" {
			continue
		}
		seen[q.Agent] = true
		r.AgentQuotes = append(r.AgentQuotes, AgentQuote{Agent: q.Agent, Line: line})
	}
	for _, s := range skips {
		if containsAgent(s.Agent) && !seen[s.Agent] {
			seen[s.Agent] = true
			r.AskSkipped = append(r.AskSkipped, s)
		}
	}
	r.refreshNotesCard()
}

// refreshNotesCard replaces the greeting card in r.Cards, inserts it in its
// CardOrder place when newly present, or removes it when the ask was declined
// or unavailable so page dots and numbering stay contiguous.
func (r *Report) refreshNotesCard() {
	card, ok := notesCard(*r)
	if !ok {
		out := r.Cards[:0]
		for _, c := range r.Cards {
			if c.ID != "notes" {
				out = append(out, c)
			}
		}
		r.Cards = out
		return
	}
	for i := range r.Cards {
		if r.Cards[i].ID == "notes" {
			r.Cards[i] = card
			return
		}
	}
	if len(r.Cards) == 0 {
		return
	}
	at := len(r.Cards)
	for i, c := range r.Cards {
		if c.ID == "advice" {
			at = i
			break
		}
	}
	r.Cards = append(r.Cards[:at], append([]Card{card}, r.Cards[at:]...)...)
}

func containsAgent(id string) bool {
	for _, a := range Agents {
		if a == id {
			return true
		}
	}
	return false
}

// isAskPath reports whether path contains a directory segment created for a
// Wrapped ask temporary directory (raw or URL-escaped).
func isAskPath(path string) bool {
	if path == "" {
		return false
	}
	check := func(s string) bool {
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
			if strings.HasPrefix(part, AskTempDirPrefix) {
				return true
			}
		}
		return false
	}
	if check(path) {
		return true
	}
	if unescaped, err := url.PathUnescape(path); err == nil && unescaped != path && check(unescaped) {
		return true
	}
	return false
}

// isAskEncodedDir reports whether a flattened directory label (such as
// Claude's "-tmp-fen-wrapped-ask-..." or Pi's "--tmp-fen-wrapped-ask-...--")
// belongs to a Wrapped ask temporary directory.
func isAskEncodedDir(name string) bool {
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, AskTempDirPrefix) || strings.Contains(name, "-"+AskTempDirPrefix) {
		return true
	}
	return isAskPath(name)
}

// isAskPrompt recognizes historical requests for year-end notes.
func isAskPrompt(text string) bool {
	text = strings.TrimSpace(text)
	return strings.HasPrefix(text, AskPromptMarker) || strings.HasPrefix(strings.ToLower(text), historicalNotePrefix)
}
