package discord

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

func discordPropertySnowflake(r *rand.Rand, unixMilli int64) string {
	return strconv.FormatUint(uint64(unixMilli-1420070400000)<<22|uint64(r.Intn(1<<22)), 10)
}

// A DM message counts as incoming only when another, non-bot account wrote it
// after the watermark and not in the future; a new account or a missing
// watermark always starts a fresh baseline instead of replaying history.
func TestPropertyWebSeenStateForwardsOnlyNewIncoming(t *testing.T) {
	proptest.Run(t, 1000, func(t *testing.T, r *rand.Rand) {
		checked := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli() + r.Int63n(int64(48*time.Hour/time.Millisecond))
		now := time.UnixMilli(checked + r.Int63n(int64(2*time.Hour/time.Millisecond)))
		st := webSeenState{Initialized: true, CheckedAt: checked, Identity: "profile:self"}
		self := discordPropertySnowflake(r, checked-int64(r.Intn(1e9)))
		sent := checked + r.Int63n(int64(4*time.Hour/time.Millisecond)) - int64(2*time.Hour/time.Millisecond)
		message := webDOMMessage{ID: discordPropertySnowflake(r, sent), Content: proptest.Printable(r, 20)}
		author := proptest.Pick(r, "other", "other", "self", "none")
		switch author {
		case "other":
			message.AuthorID = discordPropertySnowflake(r, checked-int64(r.Intn(1e9)+1))
		case "self":
			message.AuthorID = self
		}
		message.Bot = r.Intn(5) == 0
		placeholder := r.Intn(8) == 0
		if placeholder {
			message.ID = proptest.Pick(r, "pending", "", message.ID[:10])
		}
		selfID := self
		if r.Intn(10) == 0 {
			selfID = ""
		}
		want := author == "other" && message.AuthorID != self && selfID != "" && !message.Bot && !placeholder && sent > checked && sent <= now.UnixMilli()
		if got := st.incoming(message, selfID, now); got != want {
			t.Fatalf("message %+v self=%q checked=%d sent=%d now=%d: incoming=%t, want %t", message, selfID, checked, sent, now.UnixMilli(), got, want)
		}

		prior := webSeenState{Initialized: r.Intn(4) != 0, SeenIDs: []string{message.ID}, Identity: proptest.Pick(r, "profile:self", "profile:other")}
		if r.Intn(4) != 0 {
			prior.CheckedAt = checked
		}
		next := prior
		fresh := next.baseline("profile:self", now)
		keep := prior.Initialized && prior.CheckedAt > 0 && prior.Identity == "profile:self"
		if fresh == keep {
			t.Fatalf("prior %+v: baseline=%t", prior, fresh)
		}
		if fresh && (next.incoming(message, selfID, now) || next.baseline("profile:self", now.Add(time.Minute))) {
			t.Fatalf("prior %+v: fresh baseline %+v forwards history or does not stick", prior, next)
		}
	})
}

// A send is confirmed only by a response for this channel whose content,
// reply target and nonce equal the request's exactly, whether or not the body
// is base64-encoded.
func TestPropertyWebSendReceiptRequiresExactMessage(t *testing.T) {
	proptest.Run(t, 800, func(t *testing.T, r *rand.Rand) {
		text := strings.TrimSpace(proptest.Printable(r, 40) + proptest.Pick(r, "", "\n"+proptest.Printable(r, 20), proptest.Multibyte(r)))
		if text == "" {
			text = proptest.Word(r, 8)
		}
		trace := &sendTrace{channelID: discordPropertySnowflake(r, 1.7e12), text: text}
		if r.Intn(2) == 0 {
			trace.replyTo = discordPropertySnowflake(r, 1.7e12)
		}
		nonce := strconv.Itoa(r.Intn(1e9))
		id := discordPropertySnowflake(r, 1.75e12)
		message := map[string]any{"id": id, "channel_id": trace.channelID, "content": text, "nonce": nonce}
		if trace.replyTo != "" {
			message["message_reference"] = map[string]string{"message_id": trace.replyTo}
		}
		change := proptest.Pick(r, "none", "none", "suffix", "first-line", "other-text", "channel", "nonce", "reply", "id")
		switch change {
		case "suffix":
			message["content"] = text + proptest.Pick(r, " ", "\n") + proptest.Word(r, 6)
		case "first-line":
			first, _, _ := strings.Cut(text, "\n")
			if first == text {
				first += proptest.Word(r, 3)
			}
			message["content"] = first
		case "other-text":
			message["content"] = proptest.Word(r, 12) + text
		case "channel":
			message["channel_id"] = discordPropertySnowflake(r, 1.6e12)
		case "nonce":
			message["nonce"] = nonce + "0"
		case "reply":
			if trace.replyTo == "" {
				message["message_reference"] = map[string]string{"message_id": discordPropertySnowflake(r, 1.6e12)}
			} else {
				delete(message, "message_reference")
			}
		case "id":
			message["id"] = proptest.Pick(r, "pending", "", id[:12])
		}
		body, _ := json.Marshal(message)
		encoded := r.Intn(2) == 0
		if encoded {
			body = []byte(base64.StdEncoding.EncodeToString(body))
		}
		raw, _ := json.Marshal(map[string]any{"body": string(body), "base64Encoded": encoded})
		want := ""
		if change == "none" {
			want = id
		}
		if got := trace.messageID(raw, nonce); got != want {
			t.Fatalf("change %s, text %q, response %s: confirmed %q, want %q", change, text, body, got, want)
		}
	})
}

// While another poll or send holds the shared browser, every run ends within
// the lock wait; the first incomplete runs in a row exit cleanly and only the
// one that reaches the tolerated streak fails, reporting the count.
func TestPropertyWebPollBusyRunsEndOnTimeAndRetry(t *testing.T) {
	defer func(runs int, wait, limit time.Duration) {
		webRetryableRuns, webPollLockWait, webPollHardLimit = runs, wait, limit
	}(webRetryableRuns, webPollLockWait, webPollHardLimit)
	webPollHardLimit = 1500 * time.Millisecond
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		unlock, err := lockProfile(filepath.Join(home, ".fen", "discord", "shared-web-poll"))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		webRetryableRuns = 2 + r.Intn(3)
		webPollLockWait = time.Duration(2+r.Intn(12)) * time.Millisecond
		options := WebPollOptions{Home: home, SharedBrowser: true, StatePath: filepath.Join(home, "state", "dm-seen.json")}
		streak := r.Intn(2)
		for range streak {
			bumpRetryStreak(options.StatePath)
		}
		for run := 1; run <= 1+r.Intn(5); run++ {
			var output bytes.Buffer
			began := time.Now()
			err := WebPoll(context.Background(), options, &output)
			elapsed := time.Since(began)
			streak++
			if elapsed > webPollLockWait+500*time.Millisecond {
				t.Fatalf("busy run took %s with a %s lock wait", elapsed, webPollLockWait)
			}
			if output.Len() != 0 {
				t.Fatalf("busy run wrote %q", output.String())
			}
			if streak < webRetryableRuns {
				if err != nil {
					t.Fatalf("incomplete run %d of %d tolerated failed: %v", streak, webRetryableRuns, err)
				}
				continue
			}
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("(%d incomplete runs in a row)", streak)) {
				t.Fatalf("incomplete run %d with tolerance %d: %v", streak, webRetryableRuns, err)
			}
		}
	})
}
