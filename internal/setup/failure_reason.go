package setup

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
)

// failureReason turns a command's stderr into one short line that is safe to
// log and to show in status: the last line that is not a log-prefixed trace,
// with the given account names replaced and anything shaped like a credential
// removed. Without it, a failed step only said that it failed (FEN-502).
func failureReason(stderr []byte, accounts ...string) string {
	var reason string
	for _, line := range bytes.Split(stderr, []byte("\n")) {
		text := strings.TrimSpace(string(line))
		if text == "" || logPrefix.MatchString(text) {
			continue
		}
		reason = text
	}
	for _, account := range accounts {
		if account = strings.TrimSpace(account); account != "" {
			reason = strings.ReplaceAll(reason, account, "<account>")
		}
	}
	reason = secretAssignment.ReplaceAllString(reason, "$1<redacted>")
	reason = secretShaped.ReplaceAllString(reason, "<redacted>")
	reason = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, reason)
	if runes := []rune(reason); len(runes) > 240 {
		reason = string(runes[:240]) + "…"
	}
	return reason
}

var (
	logPrefix        = regexp.MustCompile(`^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} `)
	secretAssignment = regexp.MustCompile(`(?i)\b((?:access_token|refresh_token|id_token|token|api[_-]?key|secret|password)["']?\s*[:=]\s*["']?|bearer\s+)[^\s"',]+`)
	secretShaped     = regexp.MustCompile(`[A-Za-z0-9_\-+/=.]{32,}`)
)

// boundedBuffer keeps at most limit bytes of a command's output, so a chatty
// failure cannot grow memory while its reason is collected.
type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}
