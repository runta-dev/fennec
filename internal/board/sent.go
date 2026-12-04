package board

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// FEN-937: what Fennec types into an agent's session is recognised by
// what it sent, never by its wording.
//
// The typed-message mirror (FEN-279) copies what the person types straight
// into a session into its thread, and a request in review runs again on it.
// It used to tell Fennec's own input apart by fragments of its prompts
// (" reply <project> <n> ", "[KEY-n · " with " reply resolved|you|failed"),
// so shortening a prompt (FEN-862) had to change the filter too, and any
// wording change could mirror a run prompt into the thread as a message from
// the person and reopen a thread in review.
//
// Now every delivery is journalled before it is sent: each terminal.send
// (run prompts, follow-ups, steers, answers, patrol nudges, Fennec events)
// under the herdr-core terminal it goes to, and a prompt given on the agent's
// command line under its session. A user message in the agent's log is
// Fennec's own exactly when it is one of those deliveries.

// SentInput is one delivery into a session.
type SentInput struct {
	ID   string    `json:"id"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

const (
	// sentCompact is the size at which a session's journal is compacted, to
	// its newest sentKeep deliveries within half that size.
	sentKeep    = 200
	sentCompact = 4 << 20
	// sentShort: below this many characters a delivery (an answer such as
	// "yes") matches only a message logged soon after it; a person may well
	// type the same few words later.
	sentShort  = 64
	sentWithin = 10 * time.Minute
	sentMaxAge = 7 * 24 * time.Hour
)

var sentKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func sentPath(home, key string) string {
	return filepath.Join(home, ".fen/board/sent", key+".jsonl")
}

// RecordSent journals text that is about to be typed (or given on the
// command line) into a session; key is the herdr-core terminal address, or
// the session ID when the terminal does not exist yet. Record before
// sending: a delivery that then fails is never matched, while one recorded
// late could be read from the log first.
func RecordSent(home, key, text string) error {
	if home == "" || !sentKey.MatchString(key) || strings.TrimSpace(text) == "" {
		return nil
	}
	path := sentPath(home, key)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	line, err := json.Marshal(SentInput{ID: randomID(), Text: text, At: time.Now()})
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(line, '\n'))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > sentCompact {
		compactSent(path)
	}
	return nil
}

// compactSent keeps a journal's newest deliveries. A delivery appended by
// another process while this runs may be lost; it only ever grows that
// large over many days.
func compactSent(path string) {
	all := readSent(path)
	// The newest, at most sentKeep and half the size that compacts.
	start, size := len(all), 0
	for start > 0 && len(all)-start < sentKeep && size+len(all[start-1].Text) <= sentCompact/2 {
		start--
		size += len(all[start].Text)
	}
	all = all[start:]
	var b bytes.Buffer
	for _, s := range all {
		if line, err := json.Marshal(s); err == nil {
			b.Write(line)
			b.WriteByte('\n')
		}
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b.Bytes(), 0600) == nil {
		os.Rename(tmp, path)
	}
}

func readSent(path string) []SentInput {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	var out []SentInput
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	for scanner.Scan() {
		var s SentInput
		if json.Unmarshal(scanner.Bytes(), &s) == nil && s.Text != "" {
			out = append(out, s)
		}
	}
	return out
}

// SentByFennec reports whether text, which an agent's log recorded as a user
// message at at (zero when unknown), is one of Fennec's deliveries into the
// session journalled under any of keys.
func SentByFennec(home string, keys []string, text string, at time.Time) bool {
	logged := sentNorm(text)
	if logged == "" {
		return false
	}
	now := time.Now()
	for _, key := range keys {
		if !sentKey.MatchString(key) {
			continue
		}
		for _, s := range readSent(sentPath(home, key)) {
			if now.Sub(s.At) > sentMaxAge {
				continue
			}
			if sentMatches(s, logged, at) {
				return true
			}
		}
	}
	return false
}

// sentMatches compares a delivery with a logged message (normalized). The
// log may hold the delivery with its pasted image paths shown as image
// markers or dropped, so a long delivery also matches when either text
// holds the other once its leading paths are set aside. A short one must be
// the whole message, logged soon after it was sent.
func sentMatches(s SentInput, logged string, at time.Time) bool {
	sent := sentNorm(s.Text)
	bare := withoutLeadingPaths(sent)
	if sent == logged || bare == logged {
		return len([]rune(logged)) >= sentShort || at.IsZero() || !at.Before(s.At.Add(-time.Minute)) && at.Sub(s.At) <= sentWithin
	}
	if len([]rune(bare)) >= sentShort && strings.Contains(logged, bare) {
		return true
	}
	return len([]rune(logged)) >= sentShort && strings.Contains(bare, logged)
}

// sentNorm folds the whitespace terminals and agents rewrite.
func sentNorm(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// withoutLeadingPaths drops the image paths a delivery pastes before its
// text (requestDeliveryText, steer).
func withoutLeadingPaths(s string) string {
	fields := strings.Fields(s)
	i := 0
	for i < len(fields) && strings.HasPrefix(fields[i], "/") {
		i++
	}
	if i == 0 || i == len(fields) {
		return s
	}
	return strings.Join(fields[i:], " ")
}
