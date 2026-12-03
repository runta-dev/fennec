package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	webHomeURL      = "https://discord.com/channels/@me"
	webLoginURL     = "https://discord.com/login"
	maxDMsPerPoll   = 5
	maxSeenMessages = 5000
)

// DefaultWebProfileDir returns ~/.fen/discord/chromium-profile.
func DefaultWebProfileDir(home string) string {
	return filepath.Join(home, ".fen", "discord", "chromium-profile")
}

// DefaultWebStatePath returns the default seen-message state file path.
func DefaultWebStatePath(home string) string {
	if dir := strings.TrimSpace(os.Getenv("FENNEC_TRIGGER_STATE")); dir != "" {
		return filepath.Join(dir, "dm-seen.json")
	}
	return filepath.Join(home, ".fen", "discord", "dm-seen.json")
}

type webSeenState struct {
	Initialized bool     `json:"initialized"`
	SeenIDs     []string `json:"seen_ids,omitempty"`
	CheckedAt   int64    `json:"checked_at_ms,omitempty"`
	Identity    string   `json:"identity,omitempty"`
}

func (st *webSeenState) baseline(identity string, started time.Time) bool {
	if st.Initialized && st.CheckedAt > 0 && st.Identity == identity {
		return false
	}
	*st = webSeenState{Initialized: true, CheckedAt: started.UnixMilli(), Identity: identity}
	return true
}

func (st webSeenState) incoming(message webDOMMessage, selfID string, now time.Time) bool {
	if !isSnowflake(message.ID) || selfID == "" || message.AuthorID == "" || message.AuthorID == selfID || message.Bot {
		return false
	}
	snowflake, err := strconv.ParseUint(message.ID, 10, 64)
	if err != nil {
		return false
	}
	timestamp := int64(snowflake>>22) + 1420070400000
	return timestamp > st.CheckedAt && timestamp <= now.UnixMilli()
}

func loadWebSeen(path string) webSeenState {
	var st webSeenState
	data, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return webSeenState{}
	}
	return st
}

func saveWebSeen(path string, st webSeenState) error {
	if len(st.SeenIDs) > maxSeenMessages {
		st.SeenIDs = st.SeenIDs[len(st.SeenIDs)-maxSeenMessages:]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type webPageState struct {
	Path      string `json:"path"`
	LoggedOut bool   `json:"logged_out"`
	HasApp    bool   `json:"has_app"`
	HasQR     bool   `json:"has_qr"`
	SelfName  string `json:"self_name"`
	SelfID    string `json:"self_id"`
	SelfFrom  string `json:"self_from"`
	Panels    string `json:"panels"`
	DMCount   int    `json:"dm_count"`
}

const jsInspectState = `(() => {
	const path = window.location.pathname || "";
	const hasLoginForm = !!document.querySelector('input[name="email"], input[name="password"], form[class*="authBox"]');
	const qrEl = document.querySelector('[class*="qrCode"] svg[viewBox], [class*="qrCode"] img, [class*="qrCode"] canvas');
	const hasQR = !!(qrEl && qrEl.getBoundingClientRect().width >= 100);
	const loggedOut = path.startsWith("/login") || path.startsWith("/register") || hasLoginForm || hasQR;
	const hasApp = !loggedOut && !!document.querySelector('nav[aria-label="Private channels"], nav[aria-label="Servers sidebar"], section[aria-label="User area"], section[aria-label="User status and settings"], div[class*="privateChannels"]');
	let selfName = "";
	let selfID = "";
	let selfFrom = "";
	// The user area is the aria-labelled section. Class-based "panels_"
	// matches can hit other elements earlier in the DOM, so they are used
	// only when no labelled section exists (FEN-779).
	let panels = [...document.querySelectorAll('section[aria-label="User area"], section[aria-label="User status and settings"]')];
	if (!panels.length) panels = [...document.querySelectorAll('section[class*="panels_"], div[class*="panels_"]')];
	const panel = panels[0] || null;
	for (const p of panels) {
		for (const img of p.querySelectorAll('img[src*="/avatars/"]')) {
			const match = (img.getAttribute("src") || "").match(/\/avatars\/(\d{17,22})\//);
			if (match) { selfID = match[1]; selfFrom = "avatar"; break; }
		}
		if (selfID) break;
	}
	// Without a custom avatar (or while it is still loading) the image has no
	// user ID; the panel's React props still hold the current user's public ID.
	for (let i = 0; !selfID && i < panels.length; i++) {
		let node = panels[i].querySelector('[class*="avatar"]') || panels[i];
		for (let up = 0; !selfID && node && up < 4; up++, node = node.parentElement) {
			const key = Object.keys(node).find((k) => k.startsWith("__reactFiber"));
			let fiber = key ? node[key] : null;
			for (let depth = 0; fiber && depth < 40; depth++, fiber = fiber.return) {
				const props = fiber.memoizedProps || {};
				const user = props.currentUser || props.user;
				if (user && typeof user.id === "string" && /^\d{17,22}$/.test(user.id)) { selfID = user.id; selfFrom = "panel-props"; break; }
			}
		}
	}
	if (panel) {
		const nameEl = panel.querySelector('[class*="panelTitleContainer"], [class*="title_"], [class*="subtext_"]');
		selfName = nameEl ? (nameEl.textContent || "").trim() : ((panel.innerText || "").trim().split("\n")[0] || "").trim();
	}
	// Shape-only diagnostics for when the ID can't be read: never URLs or text.
	const panelInfo = panels.map((p) => p.tagName.toLowerCase() + (p.getAttribute("aria-label") ? "[" + p.getAttribute("aria-label") + "]" : "") + " imgs=" + p.querySelectorAll("img").length + " avatars=" + p.querySelectorAll('img[src*="/avatars/"]').length).join("; ");
	let dmCount = 0;
	for (const a of document.querySelectorAll('a[href^="/channels/@me/"]')) {
		if (/^\/channels\/@me\/\d{17,22}$/.test(a.getAttribute("href") || "")) dmCount++;
	}
	return { path, logged_out: loggedOut, has_app: hasApp, has_qr: hasQR, self_name: selfName, self_id: selfID, self_from: selfFrom, panels: panelInfo, dm_count: dmCount };
})()`

type webDMChannel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Unread bool   `json:"unread"`
}

const jsListDMs = `(() => {
	const out = [];
	const seen = new Set();
	const links = document.querySelectorAll('a[href^="/channels/@me/"]');
	for (const a of links) {
		const href = a.getAttribute("href") || "";
		const m = href.match(/^\/channels\/@me\/(\d{17,22})$/);
		if (!m) continue;
		const id = m[1];
		if (seen.has(id)) continue;
		seen.add(id);
		const li = a.closest('li, div[role="listitem"]') || a.parentElement;
		const aria = ((a.getAttribute("aria-label") || "") + " " + (li ? (li.getAttribute("aria-label") || "") : "")).toLowerCase();
		const hasUnreadDot = !!(li && li.querySelector('[class*="unread"], [class*="numberBadge"], [class*="pill"]'));
		const unread = aria.includes("unread") || hasUnreadDot;
		const nameEl = a.querySelector('[class*="name_"], [class*="overflow_"]') || a;
		const name = (nameEl.textContent || "").trim().split("\n")[0].trim();
		out.push({ id, name, unread });
	}
	return out;
})()`

type webDOMMessage struct {
	ID                string   `json:"id"`
	Author            string   `json:"author"`
	AuthorID          string   `json:"author_id"`
	Bot               bool     `json:"bot"`
	Content           string   `json:"content"`
	Attachments       []string `json:"attachments"`
	ImageDescriptions []string `json:"image_descriptions"`
	// Old: rendered before the newest 12; only kept in the external
	// history (FEN-795), never forwarded.
	Old bool `json:"old"`
}

const jsReadMessages = `(() => {
	const items = document.querySelectorAll('ol[data-list-id="chat-messages"] li[id^="chat-messages-"]');
	const out = [];
	let lastAuthor = "";
	let lastAuthorID = "";
	let lastBot = false;
	const start = Math.max(0, items.length - 12);
	for (let i = 0; i < items.length; i++) {
		const li = items[i];
		const m = (li.id || "").match(/^chat-messages-\d+-(\d{17,22})$/);
		if (!m) continue;
		const msgID = m[1];
		const authorEl = li.querySelector('h3 span[class*="username_"], h3 span[role="button"]');
		const avatar = li.querySelector('img[class*="avatar_"][src*="/avatars/"]');
		const avatarMatch = avatar && (avatar.getAttribute("src") || "").match(/\/avatars\/(\d+)\//);
		if (authorEl) {
			lastAuthorID = (authorEl.getAttribute("data-user-id") || (avatarMatch ? avatarMatch[1] : ""));
			lastBot = !!li.querySelector('h3 [class*="botTag"]');
		}
		let author = authorEl ? (authorEl.textContent || "").trim() : lastAuthor;
		if (author) lastAuthor = author;
		const contentEl = li.querySelector('#message-content-' + msgID) || li.querySelector('div[id^="message-content-"]');
		const content = contentEl ? (contentEl.innerText || "").trim() : "";
		const attachments = [];
		const imageDescriptions = [];
		for (const el of li.querySelectorAll('img[src*="/attachments/"]')) {
			if (el.closest('[id^="message-reply-context-"], [class*="repliedMessage"]')) continue;
			const description = (el.getAttribute("alt") || el.getAttribute("aria-label") || "").trim();
			if (description && description.toLowerCase() !== "image" && !imageDescriptions.includes(description)) imageDescriptions.push(description);
		}
		// Every attachment link of this message (not of the message it
		// replies to): images, videos, audio and files (FEN-711).
		for (const el of li.querySelectorAll('a[href*="/attachments/"], img[src*="/attachments/"], video[src*="/attachments/"], video source[src*="/attachments/"], audio[src*="/attachments/"], audio source[src*="/attachments/"]')) {
			if (el.closest('[id^="message-reply-context-"], [class*="repliedMessage"]')) continue;
			const u = el.getAttribute("href") || el.getAttribute("src") || "";
			if (u && !attachments.includes(u)) attachments.push(u);
		}
		if (!content && attachments.length === 0) continue;
		out.push({ id: msgID, author, author_id: lastAuthorID, bot: lastBot, content, attachments, image_descriptions: imageDescriptions, old: i < start });
	}
	return out;
})()`

// WebLoginOptions controls interactive QR-code / browser login for Discord Web.
type WebLoginOptions struct {
	ProfileDir string
	QROut      string
	Wait       time.Duration
}

// WebLogin launches the persistent cloud Chromium profile on Discord Web. If
// already logged in it reports logged_in immediately; otherwise it captures a
// QR code screenshot and waits for the user to scan it with Discord mobile.
func WebLogin(ctx context.Context, opts WebLoginOptions, stdout io.Writer) error {
	unlock, err := lockProfile(opts.ProfileDir)
	if err != nil {
		return err
	}
	defer unlock()

	if opts.Wait <= 0 {
		opts.Wait = 3 * time.Minute
	}
	session, err := launchChrome(ctx, opts.ProfileDir, webHomeURL)
	if err != nil {
		return err
	}
	defer session.Close()

	// Wait for initial redirect / hydration (either app shell or login QR).
	var st webPageState
	for i := 0; i < 25; i++ {
		if !sleep(ctx, time.Second) {
			return ctx.Err()
		}
		if err := session.evalJSON(ctx, jsInspectState, &st); err == nil {
			if st.HasApp {
				return json.NewEncoder(stdout).Encode(map[string]any{
					"status":  "logged_in",
					"profile": opts.ProfileDir,
				})
			}
			if st.LoggedOut && st.HasQR {
				break
			}
		}
	}

	if opts.QROut != "" {
		if err := session.screenshotPNG(ctx, opts.QROut); err != nil {
			return fmt.Errorf("discord web-login: capture qr: %w", err)
		}
	}
	_ = json.NewEncoder(stdout).Encode(map[string]any{
		"status":  "waiting_for_login",
		"qr_path": opts.QROut,
		"profile": opts.ProfileDir,
	})

	deadline := time.Now().Add(opts.Wait)
	for time.Now().Before(deadline) {
		if !sleep(ctx, 2*time.Second) {
			return ctx.Err()
		}
		var cur webPageState
		if err := session.evalJSON(ctx, jsInspectState, &cur); err == nil {
			if cur.HasApp {
				// Let cookies and IndexedDB flush cleanly to the persistent profile.
				sleep(ctx, 3*time.Second)
				return json.NewEncoder(stdout).Encode(map[string]any{
					"status":  "logged_in",
					"profile": opts.ProfileDir,
				})
			}
		}
	}
	return errors.New("discord web-login: timed out waiting for user login")
}

// WebPollOptions configures one gentle keep-alive + read-only DM check.
// WebPoll waits up to webHydrateSeconds for Discord Web to render, reloading
// and waiting again up to webHydrateAttempts times in total.
var (
	webHydrateSeconds  = 40
	webHydrateAttempts = 2
	// A 5 min monitor run is killed at 2.5 min (FEN-779: a run waiting on the
	// shared browser was killed as hung). webPollHardLimit ends the run
	// before that, with an error and saved state; webPollLockWait bounds the
	// wait for another poll or send holding the shared browser; past
	// webPollBudget no new hydration retry or DM read starts, and the DMs
	// left are reported unread so the watermark stays put.
	webPollHardLimit = 135 * time.Second
	webPollLockWait  = 40 * time.Second
	webPollBudget    = 110 * time.Second
)

// waitHydrated polls the page until the DM list and the logged-in account ID
// are readable or the login page shows. It reports whether the app is ready.
func waitHydrated(ctx context.Context, session *cdpSession, st *webPageState) bool {
	for i := 0; i < webHydrateSeconds; i++ {
		if !sleep(ctx, time.Second) {
			return false
		}
		var cur webPageState
		if err := session.evalJSON(ctx, jsInspectState, &cur); err != nil {
			continue
		}
		*st = cur
		if st.LoggedOut {
			return false
		}
		if st.HasApp && st.DMCount > 0 && st.SelfID != "" {
			return true
		}
	}
	return false
}

type WebPollOptions struct {
	Home          string
	ProfileDir    string
	SharedBrowser bool
	StatePath     string
	Project       string
	Watcher       string
	SyncWatchers  []string
	MaxDMs        int
}

// WebPoll opens Discord Web in the persistent Chromium profile, keeps the
// session alive, detects session expiry without retrying login, and emits one
// RoutineEvent JSON line per new incoming personal DM.
func WebPoll(ctx context.Context, opts WebPollOptions, stdout io.Writer) error {
	err := webPoll(ctx, opts, stdout)
	var transient *transientError
	if !errors.As(err, &transient) {
		if err == nil {
			clearRetryStreak(opts.StatePath)
		}
		return err
	}
	// FEN-779: Discord Web sometimes can't reach its gateway for a few
	// minutes (no OP_HELLO, websocket errors) while still logged in, or the
	// shared browser is busy. Nothing was forwarded and the watermark was
	// kept, so the next run catches up: count it, and only fail the run once
	// it keeps happening.
	streak := bumpRetryStreak(opts.StatePath)
	if streak < webRetryableRuns {
		log.Printf("discord web: %v; incomplete run %d/%d, will retry next run (watermark kept)", transient.err, streak, webRetryableRuns)
		return nil
	}
	updateWatchersConnection(opts.Home, opts.Project, collectWatchers(opts.Watcher, opts.SyncWatchers), "reauth", "Discord Web keeps failing to load personal DMs; check the cloud browser")
	return fmt.Errorf("%w (%d incomplete runs in a row)", transient.err, streak)
}

// transientError marks a poll that read nothing reliable for a reason that
// usually clears by itself; the watermark was not advanced.
type transientError struct{ err error }

func (e *transientError) Error() string { return e.err.Error() }
func (e *transientError) Unwrap() error { return e.err }

func transient(format string, args ...any) error {
	return &transientError{err: fmt.Errorf(format, args...)}
}

// webRetryableRuns is how many incomplete runs in a row are tolerated; the
// next one fails. At a 5 min cadence, 3 is about 15 minutes.
var webRetryableRuns = 3

func retryStreakPath(statePath string) string { return statePath + ".retry" }

// webFreshTabAfter is how many incomplete runs in a row make the next run
// replace the kept tab with a new one.
var webFreshTabAfter = 2

func readRetryStreak(statePath string) int {
	n := 0
	if data, err := os.ReadFile(retryStreakPath(statePath)); err == nil {
		n, _ = strconv.Atoi(strings.TrimSpace(string(data)))
	}
	return n
}

func bumpRetryStreak(statePath string) int {
	n := readRetryStreak(statePath) + 1
	_ = os.MkdirAll(filepath.Dir(statePath), 0700)
	_ = os.WriteFile(retryStreakPath(statePath), []byte(strconv.Itoa(n)+"\n"), 0600)
	return n
}

func clearRetryStreak(statePath string) { _ = os.Remove(retryStreakPath(statePath)) }

// captureDiag records what a not-ready page looks like at the timeout
// (FEN-779): a screenshot and a JSON with the page state, shared-browser
// tab count, memory and load, next to the monitor's state; keeps 10. It
// never stores page text, cookies or tokens.
func captureDiag(session *cdpSession, opts WebPollOptions, st webPageState, reason string) string {
	if opts.StatePath == "" || session == nil || session.conn == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	dir := filepath.Join(filepath.Dir(opts.StatePath), "diag")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ""
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	_ = session.screenshotPNG(ctx, filepath.Join(dir, stamp+".png"))
	info := map[string]any{"reason": reason, "page": st}
	if data, err := os.ReadFile("/proc/loadavg"); err == nil {
		info["loadavg"] = strings.TrimSpace(string(data))
	}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "MemAvailable:") || strings.HasPrefix(line, "MemTotal:") {
				f := strings.Fields(line)
				info[strings.TrimSuffix(f[0], ":")+"_kb"] = f[1]
			}
		}
	}
	if cdp, err := querySharedBrowserCDP(ctx, opts.Home); err == nil {
		client := &http.Client{Timeout: 3 * time.Second}
		if resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", cdp.Port)); err == nil {
			var targets []struct {
				Type string `json:"type"`
				URL  string `json:"url"`
			}
			if json.NewDecoder(resp.Body).Decode(&targets) == nil {
				pages, discord := 0, 0
				for _, t := range targets {
					if t.Type == "page" {
						pages++
						if strings.Contains(t.URL, "://discord.com/") {
							discord++
						}
					}
				}
				info["browser_pages"], info["discord_pages"] = pages, discord
			}
			_ = resp.Body.Close()
		}
	}
	raw, _ := json.MarshalIndent(info, "", "  ")
	_ = os.WriteFile(filepath.Join(dir, stamp+".json"), append(raw, '\n'), 0600)
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 20 {
		for _, e := range entries[:len(entries)-20] {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	return filepath.Join(dir, stamp+".png")
}

// webPollTabPath holds the target ID of the Discord tab web-poll keeps open
// in the shared browser between runs.
func webPollTabPath(home string) string {
	return filepath.Join(home, ".fen", "discord", "web-poll-tab")
}

func webPoll(ctx context.Context, opts WebPollOptions, stdout io.Writer) error {
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, webPollHardLimit)
	defer cancel()
	lockTarget := opts.ProfileDir
	if opts.SharedBrowser {
		lockTarget = filepath.Join(opts.Home, ".fen", "discord", "shared-web-poll")
	}
	lockCtx, lockCancel := context.WithTimeout(ctx, webPollLockWait)
	unlock, err := lockProfileContext(lockCtx, lockTarget)
	lockCancel()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return transient("discord web: shared browser busy: another Discord poll or send held it for %s", webPollLockWait)
		}
		return err
	}
	defer unlock()

	if opts.MaxDMs <= 0 {
		opts.MaxDMs = maxDMsPerPoll
	}

	var session *cdpSession
	if opts.SharedBrowser {
		// Replace the kept tab when the last runs couldn't use it.
		fresh := readRetryStreak(opts.StatePath) >= webFreshTabAfter
		var reused bool
		session, reused, err = attachPersistentTab(ctx, opts.Home, webPollTabPath(opts.Home), webHomeURL, fresh)
		if err == nil {
			log.Printf("discord web: %s", map[bool]string{true: "reusing the kept Discord tab", false: "opened a new Discord tab"}[reused])
		}
	} else {
		session, err = launchChrome(ctx, opts.ProfileDir, webHomeURL)
	}
	if err != nil {
		return err
	}
	// The hydration retry may replace the session with a fresh tab.
	defer func() { session.Close() }()

	// Give Discord Web time to hydrate naturally until the DM list and the
	// logged-in account ID are both readable, or the login page renders.
	// Hydration normally takes 1-8 s but stretches far longer when many
	// monitors and agents start at once (FEN-779: 19:49 batch restart); the
	// old fixed 25 s wait then fell through with no DMs and no account ID.
	// Wait, reload once, and wait again before failing. Two attempts stay
	// well inside the 2.5 min a 5 min monitor run is allowed.
	var st webPageState
	for attempt := 1; attempt <= webHydrateAttempts; attempt++ {
		if attempt > 1 {
			if time.Since(started)+time.Duration(webHydrateSeconds)*time.Second > webPollBudget {
				break
			}
			// Keep waiting in the same tab: the kept tab stays open for the
			// next run, so a boot that is merely slow under load finishes
			// instead of being restarted from zero (FEN-779). A tab stuck for
			// several runs is replaced at the start of a run instead.
			log.Printf("discord web: page not ready after %ds (dms=%d, account id read=%t); waiting longer", webHydrateSeconds, st.DMCount, st.SelfID != "")
		}
		if waitHydrated(ctx, session, &st) || st.LoggedOut {
			break
		}
		if err := ctx.Err(); err != nil {
			log.Printf("discord web: diagnostics %s", captureDiag(session, opts, st, "run limit"))
			return transient("discord web: page not ready within the %s run limit (dms=%d, account id read=%t): %w", webPollHardLimit, st.DMCount, st.SelfID != "", err)
		}
	}
	watchersToUpdate := collectWatchers(opts.Watcher, opts.SyncWatchers)
	if st.LoggedOut {
		updateWatchersConnection(opts.Home, opts.Project, watchersToUpdate, "reauth", "Discord Web session expired; re-login required")
		ev := sessionExpiredEvent(time.Now().UTC())
		raw, _ := json.Marshal(ev)
		_, _ = stdout.Write(append(raw, '\n'))
		log.Printf("discord web: session expired (path=%s); reported once, not retrying login", st.Path)
		return nil
	}
	if !st.HasApp {
		log.Printf("discord web: diagnostics %s", captureDiag(session, opts, st, "page did not finish loading"))
		return transient("discord web: page did not finish loading (path=%s)", st.Path)
	}
	if st.SelfID == "" {
		log.Printf("discord web: diagnostics %s", captureDiag(session, opts, st, "account not identified"))
		return transient("discord web: page not ready, account not identified after %d attempts of %ds (path=%s, dms=%d, panels=%q); no messages forwarded", webHydrateAttempts, webHydrateSeconds, st.Path, st.DMCount, st.Panels)
	}

	var dms []webDMChannel
	if err := session.evalJSON(ctx, jsListDMs, &dms); err != nil {
		updateWatchersConnection(opts.Home, opts.Project, watchersToUpdate, "reauth", "Unable to read Discord personal DMs; check login state")
		return fmt.Errorf("discord web: list DMs: %w", err)
	}
	for i := range dms {
		dms[i].Name = board.CleanDiscordName(dms[i].Name)
	}
	// FEN-818: who wrote the account's messages, and how the person writes.
	fennec := fennecSentIDs(opts.Home)
	var archive []board.ExternalMessage
	if opts.Project != "" {
		archive, _ = board.Store{Home: opts.Home, Role: "cloud"}.RecentExternal(opts.Project, 3)
	}
	updateWatchersConnection(opts.Home, opts.Project, watchersToUpdate, "connected", "Personal DMs connected")

	// Prioritize unread DMs first, then recent DMs, capped at opts.MaxDMs.
	var candidates []webDMChannel
	for _, dm := range dms {
		if dm.Unread {
			candidates = append(candidates, dm)
		}
	}
	for _, dm := range dms {
		if !dm.Unread && len(candidates) < opts.MaxDMs {
			candidates = append(candidates, dm)
		}
	}
	if len(candidates) > opts.MaxDMs {
		candidates = candidates[:opts.MaxDMs]
	}

	seenState := loadWebSeen(opts.StatePath)
	baseline := seenState.baseline(lockTarget+":"+st.SelfID, started)
	if baseline {
		if err := saveWebSeen(opts.StatePath, seenState); err != nil {
			return err
		}
	}
	seenSet := make(map[string]bool, len(seenState.SeenIDs))
	for _, id := range seenState.SeenIDs {
		seenSet[id] = true
	}

	emitted := 0
	// DMs this run could not read: CDP errors (e.g. a timed-out connection on
	// a loaded browser) or no rendered messages. Candidates are the unread and
	// most recently active DMs, so an empty list means "not loaded yet", not
	// an empty conversation (FEN-779 replay: a group DM rendered nothing in
	// 6 s under load and its new message fell behind the watermark).
	var unread []string
	for i, dm := range candidates {
		if time.Since(started) > webPollBudget || ctx.Err() != nil {
			for _, rest := range candidates[i:] {
				unread = append(unread, rest.ID)
			}
			log.Printf("discord web: run budget %s spent; %d DM(s) left for the next run", webPollBudget, len(candidates)-i)
			break
		}
		// Prefer client-side SPA click on the sidebar link so Discord switches
		// conversations without reloading the full React app and Gateway.
		var clicked bool
		clickJS := fmt.Sprintf(`(() => { const a = document.querySelector('a[href="/channels/@me/%s"]'); if (!a) return false; a.click(); return true; })()`, dm.ID)
		if err := session.evalJSON(ctx, clickJS, &clicked); err != nil || !clicked {
			if err := session.navigate(ctx, webHomeURL+"/"+dm.ID); err != nil {
				log.Printf("discord web: navigate DM %s: %v", dm.ID, err)
				unread = append(unread, dm.ID)
				continue
			}
		}
		readRendered := func() ([]webDOMMessage, error) {
			for attempt := 0; attempt < 6; attempt++ {
				if !sleep(ctx, time.Second) {
					return nil, ctx.Err()
				}
				var got []webDOMMessage
				if err := session.evalJSON(ctx, jsReadMessages, &got); err == nil && len(got) > 0 {
					return got, nil
				}
			}
			return nil, nil
		}
		// Out of time (readRendered returns the context error) leaves msgs
		// empty: the DM counts unread and the next iteration stops the loop,
		// so state is still saved and emitted messages aren't sent twice.
		msgs, _ := readRendered()
		if len(msgs) == 0 && ctx.Err() == nil {
			// A slow render in the background tab: open the conversation by
			// URL and give it one more window before counting it unread.
			if err := session.navigate(ctx, webHomeURL+"/"+dm.ID); err == nil {
				msgs, _ = readRendered()
			}
		}
		if len(msgs) == 0 {
			unread = append(unread, dm.ID)
		}
		for i := range msgs {
			msgs[i].Content = cleanWebContent(msgs[i].Content)
		}
		// FEN-795: every rendered message that is not forwarded below (older
		// ones, the account's own, ones already seen) still goes to the
		// external history, so the conversation reads in full there.
		var history []board.ExternalMessage
		for i, m := range msgs {
			if !isSnowflake(m.ID) {
				continue
			}
			if m.Old || seenSet[m.ID] {
				history = append(history, webHistoryMessage(dm, m, st.SelfID, fennec))
				continue
			}
			seenSet[m.ID] = true
			seenState.SeenIDs = append(seenState.SeenIDs, m.ID)

			if baseline || !seenState.incoming(m, st.SelfID, time.Now()) {
				history = append(history, webHistoryMessage(dm, m, st.SelfID, fennec))
				continue
			}
			author := m.Author
			if author == "" {
				author = dm.Name
			}
			replied, present := personPresence(msgs, i, st.SelfID, fennec, time.Now())
			ev := buildEvent(MessageData{
				Source:        "discord_web",
				Kind:          "personal_dm",
				MessageID:     m.ID,
				ChannelID:     dm.ID,
				ChannelName:   dm.Name,
				AuthorName:    author,
				Link:          webHomeURL + "/" + dm.ID + "/" + m.ID,
				Attachments:   DownloadAttachments(ctx, AttachmentDir(opts.Home), m.ID, webAttachments(m.Attachments)),
				PersonReplied: replied,
				PersonPresent: present,
				Recent:        recentAround(msgs, dm.Name, st.SelfID, fennec),
				StyleSamples:  styleSamples(msgs, dm.ID, st.SelfID, fennec, archive),
			}, m.Content)
			raw, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := stdout.Write(append(raw, '\n')); err != nil {
				return err
			}
			emitted++
		}
		if len(history) > 0 {
			if err := emitHistory(stdout, history); err != nil {
				return err
			}
		}
	}

	slices.Sort(seenState.SeenIDs)
	seenState.SeenIDs = slices.Compact(seenState.SeenIDs)
	if len(unread) > 0 && !baseline {
		// Advancing the watermark now would hide every message that arrived
		// before this run in the DMs it couldn't read (FEN-779). Keep it, so
		// the next run still forwards them; seen IDs prevent duplicates.
		if err := saveWebSeen(opts.StatePath, seenState); err != nil {
			return err
		}
		return transient("discord web: could not read %d of %d DMs (%s); emitted %d", len(unread), len(candidates), strings.Join(unread, ","), emitted)
	}
	if baseline {
		log.Printf("discord web: keep-alive ok; initialized DM baseline (%d messages across %d DMs)", len(seenState.SeenIDs), len(candidates))
	} else {
		log.Printf("discord web: keep-alive ok; checked %d DMs, emitted %d new message(s)", len(candidates), emitted)
	}
	seenState.CheckedAt = started.UnixMilli()
	return saveWebSeen(opts.StatePath, seenState)
}

func sessionExpiredEvent(now time.Time) RoutineEvent {
	day := now.Format("2006-01-02")
	return RoutineEvent{
		Fire: "Discord Web session expired — please re-login",
		Key:  "discord-web-session-expired-" + day,
		Link: webLoginURL,
		Detail: "The cloud Chromium Discord Web session is logged out. " +
			"Do not auto-retry login; notify the user so they can re-authenticate in the cloud browser.",
		Data: MessageData{
			Source: "discord_web",
			Kind:   "session_expired",
			Link:   webLoginURL,
		},
	}
}

func collectWatchers(primary string, extra []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, name := range append([]string{primary}, extra...) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func updateWatchersConnection(home, project string, watchers []string, state, note string) {
	for _, watcher := range watchers {
		updateWatcherConnection(home, project, watcher, state, note)
	}
}

func updateWatcherConnection(home, project, watcher, state, note string) {
	home = strings.TrimSpace(home)
	project = strings.TrimSpace(project)
	watcher = strings.TrimSpace(watcher)
	if home == "" || project == "" || watcher == "" {
		return
	}
	store := board.Store{Home: home, Role: "cloud"}
	file, err := store.Watchers(project)
	if err != nil {
		return
	}
	existing := file.Find(watcher)
	if existing == nil || existing.State != board.WatcherActive {
		return
	}
	if existing.Connection == state && existing.ConnectionNote == note {
		return
	}
	if _, err := store.UpdateWatcher(project, watcher, func(w *board.Watcher) {
		w.Connection = state
		w.ConnectionNote = note
	}); err != nil {
		log.Printf("discord web: update watcher %s/%s connection=%s: %v", project, watcher, state, err)
	}
}

// ImportWebProfile copies a logged-in Chromium user-data-dir (such as one from
// `fennec-terminal computer start`) into dstDir with 0700/0600 permissions,
// omitting transient lock and DevTools files, and swaps it atomically.
func ImportWebProfile(srcDir, dstDir string) error {
	srcDir = strings.TrimSpace(srcDir)
	dstDir = strings.TrimSpace(dstDir)
	if srcDir == "" || dstDir == "" {
		return errors.New("discord web-import-profile: both source and destination directories are required")
	}
	info, err := os.Stat(srcDir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("discord web-import-profile: source directory %q is not readable", srcDir)
	}
	unlock, err := lockProfile(dstDir)
	if err != nil {
		return err
	}
	defer unlock()

	parent := filepath.Dir(dstDir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".profile-import-*")
	if err != nil {
		return err
	}
	if err := os.Chmod(stage, 0700); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stage)
		}
	}()

	err = filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		base := filepath.Base(rel)
		if shouldSkipProfileEntry(base) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(stage, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFilePrivate(path, target)
	})
	if err != nil {
		return fmt.Errorf("discord web-import-profile: copy failed: %w", err)
	}

	backup := dstDir + ".prev"
	_ = os.RemoveAll(backup)
	hadExisting := false
	if _, err := os.Stat(dstDir); err == nil {
		if err := os.Rename(dstDir, backup); err != nil {
			return fmt.Errorf("discord web-import-profile: backup existing profile: %w", err)
		}
		hadExisting = true
	}
	if err := os.Rename(stage, dstDir); err != nil {
		if hadExisting {
			_ = os.Rename(backup, dstDir)
		}
		return fmt.Errorf("discord web-import-profile: activate imported profile: %w", err)
	}
	cleanupStage = false
	if hadExisting {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func shouldSkipProfileEntry(base string) bool {
	switch base {
	case "SingletonLock", "SingletonSocket", "SingletonCookie", "DevToolsActivePort", "LOCK", "RunningChromeVersion":
		return true
	}
	return strings.HasPrefix(base, "Singleton")
}

func copyFilePrivate(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
