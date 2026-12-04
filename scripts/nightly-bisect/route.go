package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"fennec/internal/board"
)

// ThreadOfMessage reads the thread key from a commit message: the subject
// first ("fix(x): y (FEN-812)"), then the body. 0 = none.
func ThreadOfMessage(message, key string) int {
	re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(key) + `-(\d+)\b`)
	subject, body, _ := strings.Cut(message, "\n")
	for _, part := range []string{subject, body} {
		if m := re.FindStringSubmatch(part); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return 0
}

// pushWindow: how long after the commit its thread reports it.
const pushWindow = 12 * time.Hour

var mirrorHeading = regexp.MustCompile(`^## (.+), (\d{4}-\d{2}-\d{2} \d{2}:\d{2}) \(UTC([+-]\d+)\)\s*$`)

// ThreadOfMirror finds the thread that reported pushing the commit, from
// the project's thread mirror (FEN-<n>.md files): most commits carry no key,
// but the agent that pushed one reports its hash in its thread ("pushed
// main: ff7491f2…"). A mention counts only when its line reads like a push
// report and it was written within pushWindow after the commit, so threads
// that later diagnose the commit ("root cause: bb5f128c") do not get it.
// Linked-request quotes, this tool's own messages and the skip thread do not
// count either. 0 = none.
func ThreadOfMirror(dir, sha, key, self string, committed time.Time, skip int) int {
	files, _ := filepath.Glob(filepath.Join(dir, key+"-*.md"))
	best, bestAt := 0, time.Time{}
	full, abbrev := strings.ToLower(sha), strings.ToLower(short(sha))
	for _, f := range files {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), key+"-"), ".md"))
		if err != nil || n == skip {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil || !strings.Contains(strings.ToLower(string(data)), abbrev) {
			continue
		}
		var at time.Time
		var author string
		for _, line := range strings.Split(string(data), "\n") {
			if m := mirrorHeading.FindStringSubmatch(line); m != nil {
				author = m[1]
				zone, _ := strconv.Atoi(m[3])
				at, _ = time.ParseInLocation("2006-01-02 15:04", m[2], time.FixedZone("", zone*3600))
				continue
			}
			if at.IsZero() || author == self {
				continue // before the first message: title and linked requests
			}
			l := strings.ToLower(line)
			if !strings.Contains(l, full) && !hasWord(l, abbrev) || !pushWords.MatchString(l) {
				continue
			}
			if !committed.IsZero() && (at.Before(committed.Add(-time.Hour)) || at.After(committed.Add(pushWindow))) {
				continue
			}
			if best == 0 || at.Before(bestAt) {
				best, bestAt = n, at
			}
			break
		}
	}
	return best
}

// hasWord: the hash stands alone or starts a longer hash, not inside another word.
func hasWord(text, word string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], word)
		if j < 0 {
			return false
		}
		j += i
		before := j == 0 || !isHex(text[j-1])
		if before {
			return true
		}
		i = j + 1
	}
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f'
}

// CommitMessage is the commit's message; for a merge, the messages of the
// commits it brought in follow it.
func CommitMessage(repo, sha string) (subject, message string) {
	out, err := exec.Command("git", "-C", repo, "log", "-1", "--format=%s%x00%B", sha).Output()
	if err != nil {
		return "", ""
	}
	subject, message, _ = strings.Cut(strings.TrimSpace(string(out)), "\x00")
	if parents, _ := exec.Command("git", "-C", repo, "rev-list", "--parents", "-n1", sha).Output(); len(strings.Fields(string(parents))) > 2 {
		more, _ := exec.Command("git", "-C", repo, "log", "--format=%B", sha+"^1.."+sha+"^2").Output()
		message += "\n" + string(more)
	}
	return subject, message
}

// ThreadOfRun finds a thread opened for the nightly run: one whose opening
// message links it (the CI failure monitor's thread, or one filed earlier).
// Threads that only mention the run later, and the skip thread (FEN-817
// itself), do not count. The lowest number wins. 0 = none.
func ThreadOfRun(dir, key string, run int64, skip int) int {
	files, _ := filepath.Glob(filepath.Join(dir, key+"-*.md"))
	needle := fmt.Sprintf("/runs/%d", run)
	best := 0
	for _, f := range files {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), key+"-"), ".md"))
		if err != nil || n == skip || best != 0 && n > best {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil || !strings.Contains(string(data), needle) {
			continue
		}
		if strings.Contains(openingMessage(string(data)), needle) {
			best = n
		}
	}
	return best
}

// openingMessage is the first message of a mirrored thread.
func openingMessage(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if mirrorHeading.MatchString(l) {
			end := len(lines)
			for j := i + 1; j < len(lines); j++ {
				if strings.HasPrefix(lines[j], "## ") {
					end = j
					break
				}
			}
			return strings.Join(lines[i+1:end], "\n")
		}
	}
	return ""
}

// CommitTime is when the commit was made (committer date).
func CommitTime(repo, sha string) time.Time {
	out, err := exec.Command("git", "-C", repo, "log", "-1", "--format=%cI", sha).Output()
	if err != nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, strings.TrimSpace(string(out)))
	return t
}

// Board writes to the project the way `fennec-terminal thread` does on the
// cloud computer, which holds the board.
type Board struct {
	Home    string
	Project string
	Author  string // the name follow-ups carry
	DryRun  bool
}

func (b Board) store() board.Store { return board.Store{Home: b.Home, Role: "cloud"} }

func (b Board) Request(n int) (board.Request, error) { return b.store().Request(b.Project, n) }

// SendBack adds the message to thread n: a thread that is done or waiting
// for review starts a new run on it, a working one gets it typed in.
func (b Board) SendBack(n int, body string) error {
	if b.DryRun {
		fmt.Fprintf(os.Stderr, "--- dry run: would send back to #%d ---\n%s\n", n, body)
		return nil
	}
	_, err := b.store().FollowUp(b.Project, n, b.Author, body, nil)
	return err
}

// File opens a new thread as the person (who posted origin).
func (b Board) File(origin int, title, body string) (int, error) {
	if b.DryRun {
		fmt.Fprintf(os.Stderr, "--- dry run: would file %q ---\n%s\n", title, body)
		return 0, nil
	}
	author := "you"
	if r, err := b.Request(origin); err == nil && r.Author != "" {
		author = r.Author
	}
	r, err := b.store().CreateRequest(b.Project, author, title, body)
	return r.Number, err
}

// Mirror refreshes the thread mirror and returns its folder.
func (b Board) Mirror() string {
	s := b.store()
	s.MirrorThreads(b.Project)
	return s.ThreadsPath(b.Project)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// waitLaunches lets runs that follow-ups and new threads started get going
// before the process exits.
func waitLaunches() { board.WaitLaunches() }
