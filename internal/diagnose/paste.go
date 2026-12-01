package diagnose

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"fennec/internal/wordcount"
)

// Category is one category from the agent's pasted block.
type Category struct {
	Name    string `json:"category"`
	Count   int    `json:"count"`
	Example string `json:"example"`
	Rule    string `json:"rule"`
	// Advice is what to do about it; with --fennec it is a Fennec hand-off.
	Advice string `json:"advice"`
}

const (
	pasteBegin    = "BEGIN FEN-DIAGNOSE v1"
	pasteEnd      = "END FEN-DIAGNOSE"
	maxCategories = 8
	maxExample    = 25 // words
	maxValue      = 200
)

var (
	categoryName = regexp.MustCompile(`^[a-z][a-z-]*( [a-z][a-z-]*){1,4}$`)
	// forbidden rejects quotes, paths, URLs and key-like strings.
	forbidden = regexp.MustCompile("[\"`\\\\\u201c\u201d]|(^|\\s)[~.]?/[A-Za-z0-9_.-]|[A-Za-z0-9_-]/[A-Za-z0-9_.-]+/|://|(?i)\\b(sk|pk|ghp|xox[abp])[-_][A-Za-z0-9]{6,}|(?i)(api[_ -]?key|password|secret)\\s*[:=]")
)

// ErrPaste is returned for anything that is not exactly the block.
var ErrPaste = errors.New("fen diagnose --paste: expected only the BEGIN FEN-DIAGNOSE v1 ... END FEN-DIAGNOSE block from the agent prompt")

func pasteErr(line int, why string) error {
	return fmt.Errorf("%w (line %d: %s)", ErrPaste, line, why)
}

// ParsePaste accepts only the block AgentPrompt asks for: the BEGIN line,
// 1 to 8 groups of exactly category, count, example and rule lines (blank
// lines only between groups), and the END line. Anything else is rejected.
func ParsePaste(text string) ([]Category, error) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n"), "\n")
	if len(lines) < 6 || strings.TrimSpace(lines[0]) != pasteBegin || strings.TrimSpace(lines[len(lines)-1]) != pasteEnd {
		return nil, ErrPaste
	}
	keys := []string{"category", "count", "example", "rule"}
	var out []Category
	var cur []string
	for n := 1; n < len(lines)-1; n++ {
		line := strings.TrimSpace(lines[n])
		if line == "" {
			if len(cur) != 0 {
				return nil, pasteErr(n+1, "blank line inside a category")
			}
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		if !ok || key != keys[len(cur)] {
			return nil, pasteErr(n+1, "expected "+keys[len(cur)]+":")
		}
		if value == "" || len(value) > maxValue || forbidden.MatchString(value) {
			return nil, pasteErr(n+1, "empty, too long, or has quotes, paths, URLs or key-like text")
		}
		cur = append(cur, value)
		if len(cur) < 4 {
			continue
		}
		c := Category{Name: cur[0], Example: cur[2], Rule: cur[3]}
		if !categoryName.MatchString(c.Name) {
			return nil, pasteErr(n-2, "category must be 2 to 5 lowercase words")
		}
		count, err := strconv.Atoi(cur[1])
		if err != nil || count < 1 || count > 9999 {
			return nil, pasteErr(n-1, "count must be a whole number from 1 to 9999")
		}
		c.Count = count
		if wordcount.Count(c.Example) > maxExample {
			return nil, pasteErr(n, fmt.Sprintf("example over %d words", maxExample))
		}
		out = append(out, c)
		cur = nil
		if len(out) > maxCategories {
			return nil, pasteErr(n+1, fmt.Sprintf("more than %d categories", maxCategories))
		}
	}
	if len(cur) != 0 || len(out) == 0 {
		return nil, ErrPaste
	}
	return out, nil
}

// kinds map a category to advice by words in its name and rule. The first
// match wins; the last kind matches everything.
var kinds = []struct {
	words          []string
	advice, fennec string
}{
	{[]string{"wait", "watch", "check", "monitor", "poll", "ci", "build", "test", "run", "verify", "deploy"},
		"Let the agent run and verify this itself: add the rule line, give it the done criteria, and step away until it finishes.",
		"Add the rule line, then fen launch <agent> in that folder and press Ctrl+C to detach while it runs; fen sessions and fen attach <session-id> bring you back."},
	{[]string{"context", "explain", "remind", "repeat", "background", "convention", "style", "again", "restate"},
		"Write it down once: add the rule line to the rules file your agent reads, so you stop retyping it.",
		"Add the rule line, and keep one live Fennec session per project: fen attach <session-id> returns to it with its context."},
	{[]string{"split", "parallel", "review", "several", "multiple", "batch", "each"},
		"Split it up: list the independent parts first and run them as separate sessions.",
		"Add the rule line, then run fen launch <agent> once per independent part, each in its own terminal."},
	{nil,
		"Add the rule line to the rules file your agent reads (AGENTS.md, CLAUDE.md or .cursor/rules).",
		"Add the rule line, then start the work with fen launch <agent> in that folder."},
}

// MapPaste fills each category's advice; fennec picks the Fennec hand-off.
func MapPaste(cats []Category, fennec bool, agent string) []Category {
	if agent == "" {
		agent = "<agent>"
	}
	out := make([]Category, len(cats))
	for i, c := range cats {
		text := " " + strings.ToLower(c.Name+" "+c.Rule) + " "
		for _, k := range kinds {
			hit := k.words == nil
			for _, w := range k.words {
				if strings.Contains(text, " "+w) {
					hit = true
					break
				}
			}
			if hit {
				c.Advice = k.advice
				if fennec {
					c.Advice = strings.ReplaceAll(k.fennec, "<agent>", agent)
				}
				break
			}
		}
		out[i] = c
	}
	return out
}

// PasteText writes mapped categories for a person to read.
func PasteText(cats []Category) string {
	var b strings.Builder
	b.WriteString("fen diagnose --paste: what your agent found you keep doing yourself\n")
	for i, c := range cats {
		fmt.Fprintf(&b, "\n%d. %s (%s turns)\n  For example: %s\n  Rules-file line: %s\n  Next: %s\n", i+1, c.Name, num(c.Count), c.Example, c.Rule, c.Advice)
	}
	b.WriteString("\nQuick accuracy check (copy your answers back by hand; nothing is sent):\n")
	for i, q := range AccuracyCheck {
		fmt.Fprintf(&b, "  %d. %s\n", i+1, q)
	}
	return b.String()
}
