package discord

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxMessageLength = 2000 // Discord content limit
	maxRetries       = 3
	maxRetryWait     = 60 * time.Second
)

// ErrPermanent wraps REST errors that retrying will not fix.
var ErrPermanent = errors.New("discord: permanent failure")

// Reply sends text to channelID. When mentionUserID is non-empty (server
// channels/threads), the first message prefixes <@user> and restricts
// allowed_mentions to that user. When mentionUserID is empty (DMs), no mention
// prefix is added and allowed_mentions disallows all pings. When
// replyToMessageID is non-empty, the first message replies to that message.
func (c *Client) Reply(ctx context.Context, channelID, mentionUserID, replyToMessageID, text string) error {
	if !isSnowflake(channelID) {
		return fmt.Errorf("%w: invalid channel_id %q", ErrPermanent, channelID)
	}
	if mentionUserID != "" && !isSnowflake(mentionUserID) {
		return fmt.Errorf("%w: invalid mention user id %q", ErrPermanent, mentionUserID)
	}
	if replyToMessageID != "" && !isSnowflake(replyToMessageID) {
		return fmt.Errorf("%w: invalid reply_to message id %q", ErrPermanent, replyToMessageID)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("%w: empty reply", ErrPermanent)
	}
	mention := ""
	allowedMentions := map[string]any{"parse": []string{}}
	if mentionUserID != "" {
		mention = "<@" + mentionUserID + "> "
		allowedMentions["users"] = []string{mentionUserID}
		allowedMentions["replied_user"] = true
	}
	nonceKey := channelID + ":" + mentionUserID + ":" + replyToMessageID
	parts := splitMessage(text, maxMessageLength-len(mention))
	for i, part := range parts {
		msg := map[string]any{
			"content":          part,
			"allowed_mentions": allowedMentions,
			"nonce":            nonce(nonceKey, i, text),
			"enforce_nonce":    true,
		}
		if i == 0 {
			msg["content"] = mention + part
			if replyToMessageID != "" {
				msg["message_reference"] = map[string]any{
					"message_id":         replyToMessageID,
					"channel_id":         channelID,
					"fail_if_not_exists": false,
				}
			}
		}
		if err := c.call(ctx, http.MethodPost, "/channels/"+channelID+"/messages", msg, nil); err != nil {
			return err
		}
	}
	return nil
}

// ReplyWithConfig loads the Discord config under home and sends a reply.
func ReplyWithConfig(ctx context.Context, home, channelID, mentionUserID, replyToMessageID, text string) error {
	cfg, err := LoadConfig(DefaultConfigPath(home))
	if err != nil {
		return err
	}
	client, err := New(cfg)
	if err != nil {
		return err
	}
	return client.Reply(ctx, channelID, mentionUserID, replyToMessageID, text)
}

func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.cfg.APIBase+path, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", c.cfg.BotToken)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("User-Agent", "DiscordBot (https://runfennec.com, 1)")
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			if !sleep(ctx, backoff(attempt)) {
				return ctx.Err()
			}
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode < 300:
			if out != nil && len(data) > 0 {
				return json.Unmarshal(data, out)
			}
			return nil
		case resp.StatusCode == http.StatusTooManyRequests:
			lastErr = fmt.Errorf("discord: %s %s: rate limited", method, path)
			if !sleep(ctx, retryAfter(resp, data)) {
				return ctx.Err()
			}
		case resp.StatusCode >= 500:
			lastErr = fmt.Errorf("discord: %s %s: %s", method, path, resp.Status)
			if !sleep(ctx, backoff(attempt)) {
				return ctx.Err()
			}
		default:
			return fmt.Errorf("%w: %s %s: %s: %s", ErrPermanent, method, path, resp.Status, strings.TrimSpace(string(data)))
		}
	}
	return lastErr
}

func retryAfter(resp *http.Response, body []byte) time.Duration {
	var rl struct {
		RetryAfter float64 `json:"retry_after"`
	}
	d := time.Second
	if json.Unmarshal(body, &rl) == nil && rl.RetryAfter > 0 {
		d = time.Duration(rl.RetryAfter * float64(time.Second))
	} else if s, err := strconv.ParseFloat(resp.Header.Get("Retry-After"), 64); err == nil && s > 0 {
		d = time.Duration(s * float64(time.Second))
	}
	return min(d, maxRetryWait)
}

func backoff(attempt int) time.Duration { return time.Duration(1<<attempt) * 500 * time.Millisecond }

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func nonce(key string, i int, text string) string {
	h := sha256.Sum256([]byte(key + "\x00" + strconv.Itoa(i) + "\x00" + text))
	return hex.EncodeToString(h[:])[:25]
}

func splitMessage(text string, limit int) []string {
	var parts []string
	for len(text) > limit {
		cut := limit
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		window := text[:cut]
		for _, sep := range []string{"\n\n", "\n", " "} {
			if i := strings.LastIndex(window, sep); i > limit/2 {
				cut = i
				break
			}
		}
		parts = append(parts, strings.TrimRight(text[:cut], " \n"))
		text = strings.TrimLeft(text[cut:], " \n")
	}
	if text = strings.TrimRight(text, " \n"); text != "" {
		parts = append(parts, text)
	}
	return parts
}
