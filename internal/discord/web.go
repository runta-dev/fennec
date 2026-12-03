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
	const panel = document.querySelector('section[aria-label="User area"], section[aria-label="User status and settings"], section[class*="panels_"], div[class*="panels_"]');
	if (panel) {
		const avatar = panel.querySelector('img[src*="/avatars/"]');
		const match = avatar && (avatar.getAttribute("src") || "").match(/\/avatars\/(\d+)\//);
		selfID = match ? match[1] : "";
		const nameEl = panel.querySelector('[class*="panelTitleContainer"], [class*="title_"], [class*="subtext_"]');
		selfName = nameEl ? (nameEl.textContent || "").trim() : ((panel.innerText || "").trim().split("\n")[0] || "").trim();
	}
	let dmCount = 0;
	for (const a of document.querySelectorAll('a[href^="/channels/@me/"]')) {
		if (/^\/channels\/@me\/\d{17,22}$/.test(a.getAttribute("href") || "")) dmCount++;
	}
	return { path, logged_out: loggedOut, has_app: hasApp, has_qr: hasQR, self_name: selfName, self_id: selfID, dm_count: dmCount };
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
	ID          string   `json:"id"`
	Author      string   `json:"author"`
	AuthorID    string   `json:"author_id"`
	Bot         bool     `json:"bot"`
	Content     string   `json:"content"`
	Attachments []string `json:"attachments"`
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
		if (i < start) continue;
		const contentEl = li.querySelector('#message-content-' + msgID) || li.querySelector('div[id^="message-content-"]');
		const content = contentEl ? (contentEl.innerText || "").trim() : "";
		const attachments = [];
		// Every attachment link of this message (not of the message it
		// replies to): images, videos, audio and files (FEN-711).
		for (const el of li.querySelectorAll('a[href*="/attachments/"], img[src*="/attachments/"], video[src*="/attachments/"], video source[src*="/attachments/"], audio[src*="/attachments/"], audio source[src*="/attachments/"]')) {
			if (el.closest('[id^="message-reply-context-"], [class*="repliedMessage"]')) continue;
			const u = el.getAttribute("href") || el.getAttribute("src") || "";
			if (u && !attachments.includes(u)) attachments.push(u);
		}
		if (!content && attachments.length === 0) continue;
		out.push({ id: msgID, author, author_id: lastAuthorID, bot: lastBot, content, attachments });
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
// webHydrateSeconds bounds how long WebPoll waits for Discord Web to render.
const webHydrateSeconds = 45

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
	started := time.Now()
	lockTarget := opts.ProfileDir
	if opts.SharedBrowser {
		lockTarget = filepath.Join(opts.Home, ".fen", "discord", "shared-web-poll")
	}
	unlock, err := lockProfileContext(ctx, lockTarget)
	if err != nil {
		return err
	}
	defer unlock()

	if opts.MaxDMs <= 0 {
		opts.MaxDMs = maxDMsPerPoll
	}

	var session *cdpSession
	if opts.SharedBrowser {
		session, err = attachSharedBrowser(ctx, opts.Home, webHomeURL)
	} else {
		session, err = launchChrome(ctx, opts.ProfileDir, webHomeURL)
	}
	if err != nil {
		return err
	}
	defer session.Close()

	// Give Discord Web time to hydrate naturally until the DM list and the
	// account avatar (our only source of the logged-in user ID) are both
	// rendered, or the login page is. The DM list can come from cache well
	// before the avatar loads, especially when many monitors start at once
	// (FEN-779), so waiting for the DM list alone read an empty account ID.
	var st webPageState
	for i := 0; i < webHydrateSeconds; i++ {
		if !sleep(ctx, time.Second) {
			return ctx.Err()
		}
		if err := session.evalJSON(ctx, jsInspectState, &st); err == nil {
			if st.LoggedOut || (st.HasApp && st.DMCount > 0 && st.SelfID != "") {
				break
			}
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
		updateWatchersConnection(opts.Home, opts.Project, watchersToUpdate, "reauth", "Unable to read Discord personal DMs; check login state")
		return fmt.Errorf("discord web: page did not finish loading (path=%s)", st.Path)
	}
	if st.SelfID == "" {
		return fmt.Errorf("discord web: unable to identify logged-in account after %ds (path=%s, dms=%d); no messages forwarded", webHydrateSeconds, st.Path, st.DMCount)
	}

	var dms []webDMChannel
	if err := session.evalJSON(ctx, jsListDMs, &dms); err != nil {
		updateWatchersConnection(opts.Home, opts.Project, watchersToUpdate, "reauth", "Unable to read Discord personal DMs; check login state")
		return fmt.Errorf("discord web: list DMs: %w", err)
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
	for _, dm := range candidates {
		// Prefer client-side SPA click on the sidebar link so Discord switches
		// conversations without reloading the full React app and Gateway.
		var clicked bool
		clickJS := fmt.Sprintf(`(() => { const a = document.querySelector('a[href="/channels/@me/%s"]'); if (!a) return false; a.click(); return true; })()`, dm.ID)
		if err := session.evalJSON(ctx, clickJS, &clicked); err != nil || !clicked {
			if err := session.navigate(ctx, webHomeURL+"/"+dm.ID); err != nil {
				log.Printf("discord web: navigate DM %s: %v", dm.ID, err)
				continue
			}
		}
		var msgs []webDOMMessage
		for attempt := 0; attempt < 6; attempt++ {
			if !sleep(ctx, time.Second) {
				return ctx.Err()
			}
			msgs = nil
			if err := session.evalJSON(ctx, jsReadMessages, &msgs); err == nil && len(msgs) > 0 {
				break
			}
		}
		for _, m := range msgs {
			if !isSnowflake(m.ID) || seenSet[m.ID] {
				continue
			}
			seenSet[m.ID] = true
			seenState.SeenIDs = append(seenState.SeenIDs, m.ID)

			if baseline || !seenState.incoming(m, st.SelfID, time.Now()) {
				continue
			}
			author := m.Author
			if author == "" {
				author = dm.Name
			}
			ev := buildEvent(MessageData{
				Source:      "discord_web",
				Kind:        "personal_dm",
				MessageID:   m.ID,
				ChannelID:   dm.ID,
				ChannelName: dm.Name,
				AuthorName:  author,
				Link:        webHomeURL + "/" + dm.ID + "/" + m.ID,
				Attachments: DownloadAttachments(ctx, AttachmentDir(opts.Home), m.ID, webAttachments(m.Attachments)),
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
	}

	if baseline {
		log.Printf("discord web: keep-alive ok; initialized DM baseline (%d messages across %d DMs)", len(seenState.SeenIDs), len(candidates))
	} else {
		log.Printf("discord web: keep-alive ok; checked %d DMs, emitted %d new message(s)", len(candidates), emitted)
	}
	seenState.CheckedAt = started.UnixMilli()
	slices.Sort(seenState.SeenIDs)
	seenState.SeenIDs = slices.Compact(seenState.SeenIDs)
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
