package runtime

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"fennec/internal/transcript"
)

// Pi titles its terminal "π - <folder>", and a Fennec session's folder is its
// session ID ("π - idle-single"), so every Pi session looked alike. A Pi
// session still showing that default is titled with the first line of the
// first message the person sent, read from Pi's own log, the way Claude Code
// and Antigravity name their sessions after the work.

// piTitleRead bounds how much of a log is read looking for the first message.
const piTitleRead = 512 << 10

// piTitleRunes is the longest title shown before it is cut with "…".
const piTitleRunes = 80

var piTitles = struct {
	sync.Mutex
	found map[string]string // log path → title; a log's first message never changes
}{found: map[string]string{}}

// piDefaultTitle reports whether title is what Pi shows before anyone named
// the session: "π - <folder>", "π" or nothing.
func piDefaultTitle(title, cwd string) bool {
	title = strings.TrimSpace(title)
	if title == "" || title == "π" || strings.EqualFold(title, "pi") {
		return true
	}
	rest, ok := strings.CutPrefix(title, "π")
	if !ok {
		return false
	}
	rest = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rest), "-–—:·|"))
	return rest == "" || cwd != "" && rest == filepath.Base(cwd)
}

func isPi(row map[string]any) bool {
	if labels, ok := row["labels"].(map[string]any); ok && labels["fennec.agent"] == "pi" {
		return true
	}
	return row["agent"] == "pi"
}

// piSessionsDirs are the folders Pi may log a session started in cwd to:
// Fennec's own Pi data folder on the cloud computer and Pi's default.
func piSessionsDirs(home, cwd string) []string {
	encoded := strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimPrefix(filepath.Clean(cwd), "/"))
	var dirs []string
	for _, base := range []string{os.Getenv("PI_CODING_AGENT_DIR"), filepath.Join(home, ".local/fennec/native/pi"), filepath.Join(home, ".pi/agent")} {
		if base != "" {
			dirs = append(dirs, filepath.Join(base, "sessions", "--"+encoded+"--"))
		}
	}
	return dirs
}

// PiTitle returns the first line of the first message sent in the newest Pi
// session started in cwd, or "" before there is one.
func PiTitle(home, cwd string) string {
	if !filepath.IsAbs(cwd) || home == "" {
		return ""
	}
	newest, newestTime := "", int64(0)
	for _, dir := range piSessionsDirs(home, cwd) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				continue
			}
			if info, err := entry.Info(); err == nil && info.ModTime().UnixNano() > newestTime {
				newest, newestTime = filepath.Join(dir, entry.Name()), info.ModTime().UnixNano()
			}
		}
	}
	if newest == "" {
		return ""
	}
	piTitles.Lock()
	title, ok := piTitles.found[newest]
	piTitles.Unlock()
	if ok {
		return title
	}
	title = piFirstMessage(newest)
	if title != "" {
		piTitles.Lock()
		if len(piTitles.found) > 4096 {
			piTitles.found = map[string]string{}
		}
		piTitles.found[newest] = title
		piTitles.Unlock()
	}
	return title
}

func piFirstMessage(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	reader := bufio.NewReaderSize(io.LimitReader(file, piTitleRead), 64<<10)
	var offset int64
	for {
		line, err := reader.ReadBytes('\n')
		for _, item := range transcript.Parse(line, offset) {
			if item.Kind == "user" {
				if title := titleLine(item.Text); title != "" {
					return title
				}
			}
		}
		offset += int64(len(line))
		if err != nil {
			return ""
		}
	}
}

// titleLine is the first line of text with words, spaces collapsed and cut
// to piTitleRunes.
func titleLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
		if !strings.ContainsFunc(line, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		if utf8.RuneCountInString(line) > piTitleRunes {
			runes := []rune(line)
			line = strings.TrimSpace(string(runes[:piTitleRunes-1])) + "…"
		}
		return line
	}
	return ""
}
