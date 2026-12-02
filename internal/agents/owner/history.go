package owner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
)

// The direct owner agent's history tools (FEN-314): list, read and grep the
// channel's daily history files (FEN-310) in its working directory. They
// are plain Go reads through an os.Root of that directory, so nothing
// outside it can be reached (no "..", absolute paths or symlinks out of
// it), only the day files are listed, and nothing can be written or run.

const (
	historyMaxOutput  = 12 << 10
	historyReadLines  = 400
	historyMaxMatches = 200
)

var dayName = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// historyTools are their definitions for the model.
var historyTools = []map[string]any{
	{
		"name":        "history_list",
		"description": "List the channel's history files: one per day in the person's time zone, named YYYY-MM-DD, oldest first, with their sizes.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
	},
	{
		"name":        "history_read",
		"description": "Read one day of the channel's history, with line numbers. Long days come in pages: pass offset (the first line, 1-based) and limit (lines, default 400).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"day":    map[string]any{"type": "string", "description": "The day, YYYY-MM-DD."},
				"offset": map[string]any{"type": "integer"},
				"limit":  map[string]any{"type": "integer"},
			},
			"required":             []string{"day"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "history_grep",
		"description": "Search the channel's history for a word or phrase (case-insensitive) across every day, or only the days given. Each match is `day:line: text`; context adds lines around it. regex=true treats pattern as a regular expression (RE2).",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string"},
				"regex":   map[string]any{"type": "boolean"},
				"days":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"context": map[string]any{"type": "integer", "description": "Lines before and after each match (default 0, at most 10)."},
			},
			"required":             []string{"pattern"},
			"additionalProperties": false,
		},
	},
}

// historyCall runs one history tool in dir.
func historyCall(ctx context.Context, dir, name string, raw json.RawMessage) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", fmt.Errorf("the history is not available: %v", err)
	}
	defer root.Close()
	switch name {
	case "history_list":
		days, err := historyDays(root)
		if err != nil {
			return "", err
		}
		if len(days) == 0 {
			return "(no history yet)", nil
		}
		var b strings.Builder
		for _, d := range days {
			info, err := root.Stat(d)
			if err != nil {
				continue
			}
			fmt.Fprintf(&b, "%s\t%d bytes\n", d, info.Size())
		}
		return b.String(), nil
	case "history_read":
		var in struct {
			Day           string
			Offset, Limit int
		}
		if json.Unmarshal(raw, &in) != nil {
			return "", errors.New("invalid arguments")
		}
		if !dayName.MatchString(in.Day) {
			return "", fmt.Errorf("day must be YYYY-MM-DD, got %q", in.Day)
		}
		in.Offset = max(in.Offset, 1)
		if in.Limit <= 0 || in.Limit > 2000 {
			in.Limit = historyReadLines
		}
		lines, err := readLines(root, in.Day)
		if err != nil {
			return "", err
		}
		if in.Offset > len(lines) {
			return fmt.Sprintf("(%s has %d lines)", in.Day, len(lines)), nil
		}
		end := min(len(lines), in.Offset-1+in.Limit)
		var b strings.Builder
		for i := in.Offset - 1; i < end && b.Len() < historyMaxOutput; i++ {
			fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
		}
		if end < len(lines) {
			fmt.Fprintf(&b, "(%d of %d lines; read on with offset %d)\n", end, len(lines), end+1)
		}
		return b.String(), nil
	case "history_grep":
		var in struct {
			Pattern string
			Regex   bool
			Days    []string
			Context int
		}
		if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Pattern) == "" {
			return "", errors.New("history_grep needs a pattern")
		}
		match, err := matcher(in.Pattern, in.Regex)
		if err != nil {
			return "", err
		}
		days, err := historyDays(root)
		if err != nil {
			return "", err
		}
		if len(in.Days) > 0 {
			for _, d := range in.Days {
				if !dayName.MatchString(d) {
					return "", fmt.Errorf("day must be YYYY-MM-DD, got %q", d)
				}
			}
			days = slices.DeleteFunc(days, func(d string) bool { return !slices.Contains(in.Days, d) })
		}
		around := min(max(in.Context, 0), 10)
		var b strings.Builder
		found := 0
		for _, d := range days {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			lines, err := readLines(root, d)
			if err != nil {
				continue
			}
			shown := -1
			for i, l := range lines {
				if !match(l) {
					continue
				}
				found++
				if found > historyMaxMatches || b.Len() >= historyMaxOutput {
					continue
				}
				from, to := max(0, i-around), min(len(lines)-1, i+around)
				if around > 0 && shown >= 0 && from > shown+1 {
					b.WriteString("--\n")
				}
				for j := max(from, shown+1); j <= to; j++ {
					sep := "-"
					if j == i {
						sep = ":"
					}
					fmt.Fprintf(&b, "%s:%d%s %s\n", d, j+1, sep, lines[j])
				}
				shown = to
			}
		}
		switch {
		case found == 0:
			return "(no matches)", nil
		case found > historyMaxMatches || b.Len() >= historyMaxOutput:
			fmt.Fprintf(&b, "(%d matches in all; showing the first ones, narrow the pattern or the days)\n", found)
		}
		return b.String(), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// historyDays lists the day files in root, oldest first.
func historyDays(root *os.Root) ([]string, error) {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var days []string
	for _, e := range entries {
		if e.Type().IsRegular() && dayName.MatchString(e.Name()) {
			days = append(days, e.Name())
		}
	}
	slices.Sort(days)
	return days, nil
}

func readLines(root *os.Root, day string) ([]string, error) {
	f, err := root.Open(day)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("no history for %s; history_list shows the days", day)
		}
		return nil, err
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines, sc.Err()
}

func matcher(pattern string, regex bool) (func(string) bool, error) {
	if regex {
		re, err := regexp.Compile("(?i)" + pattern)
		if err != nil {
			return nil, fmt.Errorf("pattern: %v", err)
		}
		return re.MatchString, nil
	}
	needle := strings.ToLower(pattern)
	return func(s string) bool { return strings.Contains(strings.ToLower(s), needle) }, nil
}
