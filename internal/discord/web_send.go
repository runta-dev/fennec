package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	maxDiscordMessageRunes = 2000
	minSendGap             = 3 * time.Second
)

// WebSendOptions configures sending a message as the logged-in Discord Web user
// via the shared browser's real message input box.
type WebSendOptions struct {
	Home          string
	ProfileDir    string
	SharedBrowser bool
	ChannelID     string
	GuildID       string
	ReplyTo       string
	Text          string
	Project       string
	Watcher       string
	SyncWatchers  []string
	RequestID     string
}

// WebSendResult identifies the message acknowledged by Discord's send response.
type WebSendResult struct {
	Status       string `json:"status"`
	ChannelID    string `json:"channel_id"`
	GuildID      string `json:"guild_id,omitempty"`
	MessageID    string `json:"message_id"`
	Link         string `json:"link"`
	Deduplicated bool   `json:"deduplicated,omitempty"`
}

func webChannelURL(guildID, channelID string) string {
	guildID = strings.TrimSpace(guildID)
	channelID = strings.TrimSpace(channelID)
	if guildID == "" || guildID == "@me" {
		return webHomeURL + "/" + channelID
	}
	return "https://discord.com/channels/" + guildID + "/" + channelID
}

// WebSend opens the target Discord DM or channel in the logged-in browser,
// types into Discord's own message input box with human-like pacing, submits,
// and verifies Discord's response to that exact send request.
func WebSend(ctx context.Context, opts WebSendOptions, stdout io.Writer) (result WebSendResult, sendErr error) {
	opts.ChannelID = strings.TrimSpace(opts.ChannelID)
	opts.GuildID = strings.TrimSpace(opts.GuildID)
	opts.ReplyTo = strings.TrimSpace(opts.ReplyTo)
	opts.Text = strings.TrimSpace(strings.ReplaceAll(opts.Text, "\r\n", "\n"))
	opts.RequestID = strings.TrimSpace(opts.RequestID)
	if opts.GuildID == "@me" {
		opts.GuildID = ""
	}

	if !isSnowflake(opts.ChannelID) {
		return WebSendResult{}, fmt.Errorf("discord web-send: invalid channel_id %q", opts.ChannelID)
	}
	if opts.GuildID != "" && opts.GuildID != "@me" && !isSnowflake(opts.GuildID) {
		return WebSendResult{}, fmt.Errorf("discord web-send: invalid guild_id %q", opts.GuildID)
	}
	if opts.ReplyTo != "" && !isSnowflake(opts.ReplyTo) {
		return WebSendResult{}, fmt.Errorf("discord web-send: invalid reply_to %q", opts.ReplyTo)
	}
	if opts.Text == "" {
		return WebSendResult{}, errors.New("discord web-send: empty text")
	}
	if len([]rune(opts.Text)) > maxDiscordMessageRunes {
		return WebSendResult{}, fmt.Errorf("discord web-send: text exceeds %d character limit", maxDiscordMessageRunes)
	}

	lockTarget := opts.ProfileDir
	if opts.SharedBrowser {
		lockTarget = filepath.Join(opts.Home, ".fen", "discord", "shared-web-poll")
	}
	unlock, err := lockProfileContext(ctx, lockTarget)
	if err != nil {
		return WebSendResult{}, err
	}
	defer unlock()
	receiptPath, digest := sendReceiptPath(opts)
	unlockReceipt, err := lockProfileContext(ctx, receiptPath)
	if err != nil {
		return WebSendResult{}, err
	}
	defer unlockReceipt()
	previous, err := readSendReceipt(receiptPath, digest, opts.RequestID != "")
	if err != nil {
		return WebSendResult{}, err
	}
	if previous != nil {
		if previous.Result.Status != "sent" {
			return previous.Result, fmt.Errorf("discord web-send: delivery_unknown; previous submission may have succeeded; refusing to resend (receipt: %s)", receiptPath)
		}
		result = previous.Result
		result.Deduplicated = true
		if stdout != nil {
			_ = json.NewEncoder(stdout).Encode(result)
		}
		return result, nil
	}

	// Enforce gentle pacing between consecutive sends to avoid triggering Discord rate limits.
	enforceSendPacing(ctx, opts.Home)

	targetURL := webChannelURL(opts.GuildID, opts.ChannelID)
	var session *cdpSession
	if opts.SharedBrowser {
		session, err = attachSharedBrowser(ctx, opts.Home, targetURL)
	} else {
		session, err = launchChrome(ctx, opts.ProfileDir, targetURL)
	}
	if err != nil {
		return WebSendResult{}, err
	}
	defer session.Close()
	if _, err := session.call(ctx, "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}); err != nil {
		return WebSendResult{}, fmt.Errorf("discord web-send: not_sent; enable background input: %w", err)
	}

	// Wait until either the conversation editor + messages are ready or we detect a login/captcha block.
	type editorState struct {
		Path          string `json:"path"`
		LoggedOut     bool   `json:"logged_out"`
		HasEditor     bool   `json:"has_editor"`
		HasMessages   bool   `json:"has_messages"`
		HasCaptcha    bool   `json:"has_captcha"`
		RateLimitText string `json:"rate_limit_text"`
	}
	const jsCheckEditor = `(() => {
		const path = window.location.pathname || "";
		const hasLoginForm = !!document.querySelector('input[name="email"], input[name="password"], form[class*="authBox"]');
		const loggedOut = path.startsWith("/login") || path.startsWith("/register") || hasLoginForm;
		const hasCaptcha = !!document.querySelector('iframe[src*="hcaptcha.com"], iframe[src*="challenges.cloudflare.com"], [class*="captcha"]');
		const editor = document.querySelector('div[role="textbox"][data-slate-editor="true"]');
		const hasMessages = document.querySelectorAll('ol[data-list-id="chat-messages"] li[id^="chat-messages-"]').length > 0;
		let rateLimitText = "";
		const errEl = document.querySelector('[class*="cooldown"], [class*="slowmode"], [role="alert"]');
		if (errEl) rateLimitText = (errEl.innerText || "").trim().slice(0, 120);
		return { path, logged_out: loggedOut, has_editor: !!editor, has_messages: hasMessages, has_captcha: hasCaptcha, rate_limit_text: rateLimitText };
	})()`

	var st editorState
	editorReadyAt := -1
	for i := 0; i < 25; i++ {
		if !sleep(ctx, time.Second) {
			return WebSendResult{}, ctx.Err()
		}
		if err := session.evalJSON(ctx, jsCheckEditor, &st); err == nil {
			if st.LoggedOut || st.HasCaptcha {
				break
			}
			if st.HasEditor {
				if editorReadyAt < 0 {
					editorReadyAt = i
				}
				// Wait up to 4s after editor mounts for existing messages to hydrate
				// (empty brand-new DMs will proceed after 4s).
				if st.HasMessages || i-editorReadyAt >= 4 {
					break
				}
			}
		}
	}

	watchersToUpdate := collectWatchers(opts.Watcher, opts.SyncWatchers)
	if st.LoggedOut {
		updateWatchersConnection(opts.Home, opts.Project, watchersToUpdate, "reauth", "Discord Web session expired; re-login required")
		return WebSendResult{}, errors.New("discord web-send: not logged in (Discord Web session expired)")
	}
	if st.HasCaptcha {
		return WebSendResult{}, errors.New("discord web-send: blocked by verification/captcha challenge")
	}
	if !st.HasEditor {
		return WebSendResult{}, fmt.Errorf("discord web-send: message input box not found on %s (check channel access or login state)", st.Path)
	}
	expectedPath := strings.TrimPrefix(targetURL, "https://discord.com")
	if st.Path != expectedPath {
		return WebSendResult{}, fmt.Errorf("discord web-send: not_sent; opened %s instead of %s", st.Path, expectedPath)
	}
	trace := &sendTrace{channelID: opts.ChannelID, text: opts.Text, replyTo: opts.ReplyTo}
	session.onEvent = trace.event
	if _, err := session.call(ctx, "Network.enable", map[string]any{}); err != nil {
		return WebSendResult{}, fmt.Errorf("discord web-send: not_sent; enable delivery tracking: %w", err)
	}
	var initial sendEditorSnapshot
	if err := session.evalJSON(ctx, jsSendEditorSnapshot, &initial); err != nil {
		return WebSendResult{}, err
	}
	if initial.Text != "" && initial.Text != opts.Text {
		return WebSendResult{}, errors.New("discord web-send: not_sent; conversation has an unrelated draft; leaving it unchanged")
	}

	// Optional reply-to: move real pointer onto the target message so Discord's
	// hover action bar mounts, then click its Reply button.
	if opts.ReplyTo != "" {
		type box struct {
			Found bool    `json:"found"`
			X     float64 `json:"x"`
			Y     float64 `json:"y"`
		}
		scrollJS := fmt.Sprintf(`(() => {
			const li = document.querySelector('li[id^="chat-messages-"][id$="-%s"]');
			if (!li) return false;
			li.scrollIntoView({ block: "center" });
			return true;
		})()`, opts.ReplyTo)
		var scrolled bool
		if err := session.evalJSON(ctx, scrollJS, &scrolled); err != nil || !scrolled {
			return WebSendResult{}, fmt.Errorf("discord web-send: reply_to message %s not found in recent conversation", opts.ReplyTo)
		}
		if !sleep(ctx, 200*time.Millisecond) {
			return WebSendResult{}, ctx.Err()
		}
		locJS := fmt.Sprintf(`(() => {
			const li = document.querySelector('li[id^="chat-messages-"][id$="-%s"]');
			if (!li) return { found: false };
			const r = li.getBoundingClientRect();
			return { found: true, x: r.left + Math.min(180, r.width / 2), y: r.top + Math.min(24, r.height / 2) };
		})()`, opts.ReplyTo)
		var b box
		if err := session.evalJSON(ctx, locJS, &b); err != nil || !b.Found {
			return WebSendResult{}, fmt.Errorf("discord web-send: reply_to message %s not found in recent conversation", opts.ReplyTo)
		}
		_, _ = session.call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": b.X - 5, "y": b.Y})
		_, _ = session.call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": b.X, "y": b.Y})
		if !sleep(ctx, 400*time.Millisecond) {
			return WebSendResult{}, ctx.Err()
		}
		clickReplyJS := fmt.Sprintf(`(() => {
			const li = document.querySelector('li[id^="chat-messages-"][id$="-%s"]');
			if (!li) return "not_found";
			const btn = li.querySelector('[aria-label="Reply"], [aria-label="\u56de\u590d"]');
			if (!btn) return "no_button";
			btn.click();
			return "ok";
		})()`, opts.ReplyTo)
		var replyRes string
		if err := session.evalJSON(ctx, clickReplyJS, &replyRes); err != nil {
			return WebSendResult{}, err
		}
		if replyRes == "no_button" {
			openMenuJS := fmt.Sprintf(`(() => {
				const message = document.querySelector('li[id^="chat-messages-"][id$="-%s"] [role="article"]');
				if (!message) return false;
				const box = message.getBoundingClientRect();
				message.dispatchEvent(new MouseEvent('contextmenu', {bubbles: true, cancelable: true, button: 2, clientX: box.left + 80, clientY: box.top + 10}));
				return true;
			})()`, opts.ReplyTo)
			var opened bool
			if err := session.evalJSON(ctx, openMenuJS, &opened); err != nil || !opened {
				return WebSendResult{}, fmt.Errorf("discord web-send: could not open reply menu for %s", opts.ReplyTo)
			}
			for attempt := 0; attempt < 60; attempt++ {
				if !sleep(ctx, 250*time.Millisecond) {
					return WebSendResult{}, ctx.Err()
				}
				var clicked bool
				if err := session.evalJSON(ctx, `(() => { const button = document.querySelector('[role="menu"] #message-reply'); if (!button) return false; button.click(); return true; })()`, &clicked); err != nil {
					return WebSendResult{}, err
				}
				if clicked {
					replyRes = "ok"
					break
				}
			}
		}
		if replyRes != "ok" {
			return WebSendResult{}, fmt.Errorf("discord web-send: could not attach reply_to %s (%s)", opts.ReplyTo, replyRes)
		}
		if !sleep(ctx, 400*time.Millisecond) {
			return WebSendResult{}, ctx.Err()
		}
	}

	// Focus the real Slate message input box.
	var focused bool
	const jsFocusEditor = `(() => {
		const el = document.querySelector('div[role="textbox"][data-slate-editor="true"]');
		if (!el) return false;
		el.focus();
		el.click();
		const range = document.createRange();
		range.selectNodeContents(el);
		const selection = window.getSelection();
		selection.removeAllRanges();
		selection.addRange(range);
		return true;
	})()`
	if err := session.evalJSON(ctx, jsFocusEditor, &focused); err != nil || !focused {
		return WebSendResult{}, errors.New("discord web-send: failed to focus message input box")
	}
	if !sleep(ctx, 350*time.Millisecond) {
		return WebSendResult{}, ctx.Err()
	}

	// Type line-by-line via CDP Input.insertText (Shift+Enter for newlines) with gentle pacing.
	lines := strings.Split(strings.ReplaceAll(opts.Text, "\r\n", "\n"), "\n")
	for idx, line := range lines {
		if line != "" {
			if _, err := session.call(ctx, "Input.insertText", map[string]any{"text": line}); err != nil {
				return WebSendResult{}, fmt.Errorf("discord web-send: insert text: %w", err)
			}
		}
		if idx < len(lines)-1 {
			if err := session.dispatchKey(ctx, "Enter", "Enter", 13, 8); err != nil { // modifiers 8 = Shift
				return WebSendResult{}, fmt.Errorf("discord web-send: insert newline: %w", err)
			}
			if !sleep(ctx, 120*time.Millisecond) {
				return WebSendResult{}, ctx.Err()
			}
		}
	}
	if !sleep(ctx, 350*time.Millisecond) {
		return WebSendResult{}, ctx.Err()
	}
	var before sendEditorSnapshot
	if err := session.evalJSON(ctx, jsSendEditorSnapshot, &before); err != nil {
		return WebSendResult{}, err
	}
	if before.Path != expectedPath || !before.Focused || !before.HasFocus || before.Text != opts.Text {
		failed := &webSendReceipt{CreatedAt: time.Now(), UpdatedAt: time.Now(), Digest: digest, Before: initial, After: before, Result: WebSendResult{Status: "not_sent", ChannelID: opts.ChannelID, GuildID: opts.GuildID}}
		if err := writeSendReceipt(receiptPath, failed); err != nil {
			return failed.Result, fmt.Errorf("discord web-send: not_sent; editor verification failed; save diagnostic: %w", err)
		}
		return failed.Result, fmt.Errorf("discord web-send: not_sent; editor verification failed (path=%s focused=%t document_focus=%t text_matches=%t; receipt: %s)", before.Path, before.Focused, before.HasFocus, before.Text == opts.Text, receiptPath)
	}
	receipt := &webSendReceipt{
		CreatedAt: time.Now(), UpdatedAt: time.Now(), Digest: digest, Before: before,
		Result: WebSendResult{Status: "delivery_unknown", ChannelID: opts.ChannelID, GuildID: opts.GuildID},
	}
	if err := writeSendReceipt(receiptPath, receipt); err != nil {
		return WebSendResult{}, fmt.Errorf("discord web-send: not_sent; save submission guard: %w", err)
	}
	defer func() {
		if result.Status == "" {
			result = receipt.Result
		}
		receipt.Result = result
		receipt.UpdatedAt = time.Now()
		for _, request := range trace.requests {
			receipt.Requests = append(receipt.Requests, request)
		}
		if err := writeSendReceipt(receiptPath, receipt); err != nil {
			sendErr = fmt.Errorf("discord web-send: status=%s message_id=%s; save receipt: %w", result.Status, result.MessageID, err)
		}
		if sendErr != nil {
			sendErr = fmt.Errorf("%w (delivery=%s; receipt: %s)", sendErr, result.Status, receiptPath)
		}
		log.Printf("discord web-send: status=%s channel=%s message=%s requests=%d receipt=%s", result.Status, opts.ChannelID, result.MessageID, len(trace.requests), receiptPath)
		if sendErr == nil && stdout != nil {
			_ = json.NewEncoder(stdout).Encode(result)
		}
	}()

	// Press Enter to submit the message.
	if err := session.dispatchKey(ctx, "Enter", "Enter", 13, 0); err != nil {
		return WebSendResult{}, fmt.Errorf("discord web-send: submit message: %w", err)
	}
	recordSendTime(opts.Home)

	lastObservationOK := false
	for attempt := 0; attempt < 12; attempt++ {
		if !sleep(ctx, time.Second) {
			return WebSendResult{}, ctx.Err()
		}
		var postState editorState
		lastObservationOK = session.evalJSON(ctx, jsSendEditorSnapshot, &receipt.After) == nil
		if messageID := trace.confirm(ctx, session); messageID != "" {
			return WebSendResult{Status: "sent", ChannelID: opts.ChannelID, GuildID: opts.GuildID, MessageID: messageID, Link: targetURL + "/" + messageID}, nil
		}
		if trace.rejected() {
			return WebSendResult{Status: "not_sent", ChannelID: opts.ChannelID, GuildID: opts.GuildID}, errors.New("discord web-send: Discord rejected the send request; see receipt for HTTP status")
		}
		if err := session.evalJSON(ctx, jsCheckEditor, &postState); err == nil {
			if postState.HasCaptcha {
				return WebSendResult{}, errors.New("discord web-send: blocked by verification/captcha after submit")
			}
			if postState.LoggedOut {
				updateWatchersConnection(opts.Home, opts.Project, watchersToUpdate, "reauth", "Discord Web session expired; re-login required")
				return WebSendResult{}, errors.New("discord web-send: session expired during send")
			}
		}
	}
	if lastObservationOK && len(trace.requests) == 0 && receipt.After.Path == expectedPath && receipt.After.Focused && receipt.After.Text == opts.Text {
		return WebSendResult{Status: "not_sent", ChannelID: opts.ChannelID, GuildID: opts.GuildID}, errors.New("discord web-send: no send request observed; message remains in editor")
	}
	return WebSendResult{}, errors.New("discord web-send: delivery_unknown; no conclusive server receipt; do not resend automatically")
}

func (s *cdpSession) dispatchKey(ctx context.Context, key, code string, vk, modifiers int) error {
	for _, typ := range []string{"keyDown", "keyUp"} {
		params := map[string]any{
			"type":                  typ,
			"key":                   key,
			"code":                  code,
			"windowsVirtualKeyCode": vk,
			"nativeVirtualKeyCode":  vk,
			"modifiers":             modifiers,
		}
		if typ == "keyDown" && key == "Enter" {
			params["text"] = "\r"
			params["unmodifiedText"] = "\r"
		}
		_, err := s.call(ctx, "Input.dispatchKeyEvent", params)
		if err != nil {
			return err
		}
	}
	return nil
}

func sendStampPath(home string) string {
	return filepath.Join(home, ".fen", "discord", "web-send-last.txt")
}

func enforceSendPacing(ctx context.Context, home string) {
	if home == "" {
		return
	}
	raw, err := os.ReadFile(sendStampPath(home))
	if err != nil {
		return
	}
	ns, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || ns <= 0 {
		return
	}
	elapsed := time.Since(time.Unix(0, ns))
	if elapsed < minSendGap {
		sleep(ctx, minSendGap-elapsed)
	}
}

func recordSendTime(home string) {
	if home == "" {
		return
	}
	p := sendStampPath(home)
	_ = os.MkdirAll(filepath.Dir(p), 0700)
	_ = os.WriteFile(p, []byte(strconv.FormatInt(time.Now().UnixNano(), 10)+"\n"), 0600)
}
