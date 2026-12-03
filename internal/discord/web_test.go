package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/board"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWebPollEmitsOnlyNewIncomingDMs(t *testing.T) {
	home := t.TempDir()
	selfID := "111111111111111111"
	otherID := "222222222222222222"
	var messages []webDOMMessage
	inspections, tabs, neverReady, readFails, listAlive, closes := 0, 0, false, false, false, 0
	defer func(seconds int) { webHydrateSeconds = seconds }(webHydrateSeconds)
	webHydrateSeconds = 2
	// Each failure case below must surface at once; the streak tolerance
	// has its own check at the end.
	defer func(runs int) { webRetryableRuns = runs }(webRetryableRuns)
	webRetryableRuns = 1
	upgrader := websocket.Upgrader{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/devtools/", func(writer http.ResponseWriter, request *http.Request) {
		connection, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		defer connection.Close()
		for {
			var command struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
				Params struct {
					Expression string `json:"expression"`
					URL        string `json:"url"`
				} `json:"params"`
			}
			if err := connection.ReadJSON(&command); err != nil {
				return
			}
			if command.Method == "Target.createTarget" {
				tabs++
			}
			result := map[string]any{}
			if command.Method == "Target.createTarget" {
				result["targetId"] = "test"
			}
			if command.Method == "Runtime.evaluate" {
				var value any = true
				switch command.Params.Expression {
				case jsInspectState:
					// FEN-779: under load the app shell renders long before the
					// DM list and the account avatar. The first poll's whole
					// first attempt sees neither, then the DM list without the
					// account, so it has to reload and wait again.
					inspections++
					switch {
					case neverReady || inspections <= 2:
						value = webPageState{HasApp: true}
					case inspections == 3:
						value = webPageState{HasApp: true, DMCount: 1}
					default:
						value = webPageState{HasApp: true, DMCount: 1, SelfID: selfID}
					}
				case jsListDMs:
					value = []webDMChannel{{ID: "333333333333333333", Name: "Friend"}}
				case jsReadMessages:
					value = messages
				}
				result["result"] = map[string]any{"value": value}
				if readFails && command.Params.Expression == jsReadMessages {
					result["exceptionDetails"] = map[string]any{"text": "read timed out"}
				}
			}
			if err := connection.WriteJSON(map[string]any{"id": command.ID, "result": result}); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/json/close/test", func(writer http.ResponseWriter, request *http.Request) { closes++ })
	// The kept tab (FEN-779) is listed only when listAlive is set.
	mux.HandleFunc("/json/list", func(writer http.ResponseWriter, request *http.Request) {
		if !listAlive {
			_, _ = writer.Write([]byte("[]"))
			return
		}
		_, _ = writer.Write([]byte(`[{"id":"test","type":"page","url":"https://discord.com/channels/@me"}]`))
	})
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	socket := filepath.Join(home, ".fen", "computer", "service.sock")
	if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
		t.Fatal(err)
	}
	unixListener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	cdpServer := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_ = json.NewEncoder(writer).Encode(sharedCDPInfo{Port: listener.Addr().(*net.TCPAddr).Port, WSURL: "ws://" + listener.Addr().String() + "/devtools/browser/test"})
	})}
	go func() { _ = cdpServer.Serve(unixListener) }()
	defer cdpServer.Close()
	options := WebPollOptions{Home: home, SharedBrowser: true, StatePath: filepath.Join(home, "state", "dm-seen.json")}
	messageAt := func(at time.Time, authorID string) webDOMMessage {
		return webDOMMessage{ID: strconv.FormatInt((at.UnixMilli()-1420070400000)<<22, 10), AuthorID: authorID, Content: "Fixture"}
	}
	// poll counts the fires; FEN-795's lines that only record messages in
	// the external history are not events.
	poll := func(want int) string {
		t.Helper()
		var output bytes.Buffer
		if err := WebPoll(context.Background(), options, &output); err != nil {
			t.Fatal(err)
		}
		if got := bytes.Count(output.Bytes(), []byte("\n{\"fire\":")) + bytes.Count(output.Bytes()[:min(output.Len(), 8)], []byte("{\"fire\":")); got != want {
			t.Fatalf("got %d events, want %d: %s", got, want, output.String())
		}
		return output.String()
	}
	messages = []webDOMMessage{messageAt(time.Now().Add(-24*time.Hour), otherID)}
	releaseProfile, err := lockProfile(filepath.Join(home, ".fen", "discord", "shared-web-poll"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(150*time.Millisecond, releaseProfile)
	poll(0)
	if tabs != 1 {
		t.Fatalf("tabs = %d, want 1 (one tab, waited on twice)", tabs)
	}
	messages = []webDOMMessage{messageAt(time.Now().Add(-23*time.Hour), otherID)}
	poll(0)
	now := time.Now()
	messages = []webDOMMessage{messageAt(now, selfID), messageAt(now.Add(time.Millisecond), otherID)}
	messages[1].Bot = true
	// Not forwarded, but kept: the account's own message as sent.
	if out := poll(0); !strings.Contains(out, `"author_id":"`+selfID+`"`) || !strings.Contains(out, `"outgoing":true`) {
		t.Fatalf("own message not recorded as sent: %s", out)
	}
	messages = []webDOMMessage{messageAt(time.Now(), otherID)}
	poll(1)
	poll(0)

	// FEN-779: a run that can't read a DM must not advance the watermark,
	// or a message that arrived before it would never be forwarded.
	readFails = true
	messages = []webDOMMessage{messageAt(time.Now(), otherID)}
	var failed bytes.Buffer
	if err := WebPoll(context.Background(), options, &failed); err == nil || !strings.Contains(err.Error(), "could not read 1 of 1 DMs") || failed.Len() != 0 {
		t.Fatalf("unreadable DM poll: err=%v output=%q", err, failed.String())
	}
	readFails = false
	poll(1)
	poll(0)

	// Out of run budget: nothing is read, nothing forwarded, the watermark
	// stays, and the next run forwards the message.
	budgetMessage := messageAt(time.Now(), otherID)
	messages = []webDOMMessage{budgetMessage}
	savedBudget := webPollBudget
	webPollBudget = 0
	var spent bytes.Buffer
	if err := WebPoll(context.Background(), options, &spent); err == nil || !strings.Contains(err.Error(), "could not read 1 of 1 DMs") || spent.Len() != 0 {
		t.Fatalf("budget-spent poll: err=%v output=%q", err, spent.String())
	}
	webPollBudget = savedBudget
	poll(1)

	// Nothing rendered in a recent DM counts as unread too: the replay's
	// group DM showed no messages in time and its new one fell behind.
	pending := messageAt(time.Now(), otherID)
	messages = nil
	var empty bytes.Buffer
	if err := WebPoll(context.Background(), options, &empty); err == nil || !strings.Contains(err.Error(), "could not read 1 of 1 DMs") || empty.Len() != 0 {
		t.Fatalf("empty DM poll: err=%v output=%q", err, empty.String())
	}
	messages = []webDOMMessage{pending}
	poll(1)

	// Another poll or send holding the shared browser: fail fast and clearly
	// instead of waiting until the monitor kills the run as hung (FEN-779).
	holder, err := lockProfile(filepath.Join(home, ".fen", "discord", "shared-web-poll"))
	if err != nil {
		t.Fatal(err)
	}
	savedWait := webPollLockWait
	webPollLockWait = 300 * time.Millisecond
	busyStarted := time.Now()
	var busy bytes.Buffer
	err = WebPoll(context.Background(), options, &busy)
	holder()
	webPollLockWait = savedWait
	if err == nil || !strings.Contains(err.Error(), "shared browser busy") || busy.Len() != 0 || time.Since(busyStarted) > 5*time.Second {
		t.Fatalf("busy poll: err=%v output=%q took=%s", err, busy.String(), time.Since(busyStarted))
	}

	// A page that never shows the account fails after the bounded attempts,
	// naming them, instead of forwarding anything.
	neverReady, tabs = true, 0
	var output bytes.Buffer
	err = WebPoll(context.Background(), options, &output)
	if err == nil || !strings.Contains(err.Error(), "account not identified after 2 attempts of 2s") || output.Len() != 0 || tabs != 1 {
		t.Fatalf("never-ready poll: err=%v output=%q tabs=%d", err, output.String(), tabs)
	}

	// FEN-779 recurrence: Discord can't reach its gateway for a few minutes
	// while still logged in. Such runs are retryable: exit cleanly with
	// nothing forwarded, fail only the third in a row, reset after success.
	clearRetryStreak(options.StatePath)
	webRetryableRuns = 3
	for run := 1; run <= 3; run++ {
		output.Reset()
		err = WebPoll(context.Background(), options, &output)
		if run < 3 && (err != nil || output.Len() != 0) {
			t.Fatalf("incomplete run %d should be retryable: err=%v output=%q", run, err, output.String())
		}
		if run == 3 && (err == nil || !strings.Contains(err.Error(), "3 incomplete runs in a row")) {
			t.Fatalf("third incomplete run should fail: err=%v", err)
		}
	}
	neverReady, inspections = false, 3
	messages = nil
	messages = []webDOMMessage{messageAt(time.Now(), otherID)}
	output.Reset()
	if err = WebPoll(context.Background(), options, &output); err != nil || bytes.Count(output.Bytes(), []byte("\n")) != 1 {
		t.Fatalf("recovered run: err=%v output=%q", err, output.String())
	}
	if _, statErr := os.Stat(retryStreakPath(options.StatePath)); !os.IsNotExist(statErr) {
		t.Fatalf("retry streak not cleared after a good run: %v", statErr)
	}
	neverReady = true
	webRetryableRuns = 1

	// A Discord page this monitor didn't create is neither adopted nor
	// closed; the kept tab it did create is reused; after two incomplete
	// runs in a row the next run replaces it and closes the old one.
	neverReady, listAlive, tabs, closes = false, true, 0, 0
	clearRetryStreak(options.StatePath)
	_ = os.Remove(webPollTabPath(home))
	_ = os.Remove(webPollTabPath(home) + ".created")
	output.Reset()
	if err = WebPoll(context.Background(), options, &output); err != nil || tabs != 1 || closes != 0 {
		t.Fatalf("foreign tab must be left alone: err=%v tabs=%d closes=%d", err, tabs, closes)
	}
	if err = WebPoll(context.Background(), options, &output); err != nil || tabs != 1 || closes != 0 {
		t.Fatalf("reuse own kept tab: err=%v tabs=%d closes=%d", err, tabs, closes)
	}
	tabs = 0
	bumpRetryStreak(options.StatePath)
	bumpRetryStreak(options.StatePath)
	if err = WebPoll(context.Background(), options, &output); err != nil || tabs != 1 || closes != 1 {
		t.Fatalf("replace stuck kept tab: err=%v tabs=%d closes=%d", err, tabs, closes)
	}
	neverReady, listAlive = true, false

	// The hard run limit ends a stuck poll on time, with an error.
	savedLimit := webPollHardLimit
	webPollHardLimit = 1500 * time.Millisecond
	limitStarted := time.Now()
	output.Reset()
	err = WebPoll(context.Background(), options, &output)
	webPollHardLimit = savedLimit
	if err == nil || !strings.Contains(err.Error(), "page not ready within the 1.5s run limit") || output.Len() != 0 || time.Since(limitStarted) > 5*time.Second {
		t.Fatalf("hard-limit poll: err=%v output=%q took=%s", err, output.String(), time.Since(limitStarted))
	}
}

func TestWebPollWatermarkAcrossRestarts(t *testing.T) {
	started := time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC)
	messageAt := func(at time.Time) webDOMMessage {
		return webDOMMessage{ID: strconv.FormatInt((at.UnixMilli()-1420070400000)<<22, 10), AuthorID: "222222222222222222"}
	}
	path := filepath.Join(t.TempDir(), "dm-seen.json")
	state := loadWebSeen(path)
	if !state.baseline("profile:self", started) {
		t.Fatal("first poll must seed baseline")
	}
	if state.incoming(messageAt(started.Add(-24*time.Hour)), "111111111111111111", started) {
		t.Fatal("first poll forwarded history")
	}
	if err := saveWebSeen(path, state); err != nil {
		t.Fatal(err)
	}
	restarted := loadWebSeen(path)
	if restarted.baseline("profile:self", started.Add(5*time.Minute)) {
		t.Fatal("restart lost persisted baseline")
	}
	for _, offset := range []time.Duration{-24 * time.Hour, -time.Millisecond, 0} {
		if restarted.incoming(messageAt(started.Add(offset)), "111111111111111111", started.Add(5*time.Minute)) {
			t.Fatalf("restart forwarded unseen history at offset %v", offset)
		}
	}
	if !restarted.incoming(messageAt(started.Add(time.Minute)), "111111111111111111", started.Add(5*time.Minute)) {
		t.Fatal("restart dropped a genuinely new incoming DM")
	}
	if !restarted.baseline("other-profile:self", started.Add(10*time.Minute)) {
		t.Fatal("profile switch must reset baseline")
	}
	if restarted.incoming(messageAt(started.Add(time.Minute)), "111111111111111111", started.Add(10*time.Minute)) {
		t.Fatal("profile switch replayed history")
	}
	if !restarted.baseline("other-profile:other-account", started.Add(15*time.Minute)) {
		t.Fatal("account switch must reset baseline")
	}
	legacy := webSeenState{Initialized: true, SeenIDs: []string{"1577583621668081664"}}
	if !legacy.baseline("profile:self", started) || legacy.CheckedAt != started.UnixMilli() {
		t.Fatal("legacy seen-ID state must migrate without backfilling")
	}
}

func TestWebPollIgnoresOutgoingAndUnknownMessages(t *testing.T) {
	started := time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC)
	state := webSeenState{CheckedAt: started.UnixMilli()}
	messageID := strconv.FormatInt((started.Add(time.Second).UnixMilli()-1420070400000)<<22, 10)
	for _, test := range []struct {
		name     string
		message  webDOMMessage
		selfID   string
		incoming bool
	}{
		{"incoming", webDOMMessage{ID: messageID, AuthorID: "other"}, "self", true},
		{"own renamed display name", webDOMMessage{ID: messageID, AuthorID: "self", Author: "Different display name"}, "self", false},
		{"delegated test send", webDOMMessage{ID: messageID, AuthorID: "self", Content: "FEN-554 send verification"}, "self", false},
		{"bot test reply", webDOMMessage{ID: messageID, AuthorID: "bot", Bot: true}, "self", false},
		{"unknown author", webDOMMessage{ID: messageID}, "self", false},
		{"unknown account", webDOMMessage{ID: messageID, AuthorID: "other"}, "", false},
		{"invalid ID", webDOMMessage{ID: "bad", AuthorID: "other"}, "self", false},
		{"overflow ID", webDOMMessage{ID: "9999999999999999999999", AuthorID: "other"}, "self", false},
		{"future ID", webDOMMessage{ID: strconv.FormatInt((started.Add(time.Hour).UnixMilli()-1420070400000)<<22, 10), AuthorID: "other"}, "self", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := state.incoming(test.message, test.selfID, started.Add(time.Minute)); got != test.incoming {
				t.Fatalf("incoming = %v, want %v", got, test.incoming)
			}
		})
	}
}

func TestWebDOMGroupedMessageIdentity(t *testing.T) {
	if _, err := findChrome(); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := launchChrome(ctx, t.TempDir(), "about:blank")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	html := `<section aria-label="User area"><img src="/avatars/111111111111111111/avatar.png"><span class="title_test">Self</span></section><ol data-list-id="chat-messages">`
	for index := 0; index < 14; index++ {
		messageID := fmt.Sprintf("157792384493971%04d", index)
		header := ""
		if index == 0 {
			header = `<img class="avatar_test" src="/avatars/111111111111111111/avatar.png"><h3><span class="username_test">Renamed self</span></h3>`
		}
		if index == 13 {
			header = `<img class="avatar_test" src="/avatars/222222222222222222/avatar.png"><h3><span class="username_test">Test bot</span><span class="botTag_test">APP</span></h3><img src="https://cdn.discordapp.com/attachments/1/2/screenshot.png" alt="Screenshot description">`
		}
		html += fmt.Sprintf(`<li id="chat-messages-333333333333333333-%s">%s<div id="message-content-%s">Message</div></li>`, messageID, header, messageID)
	}
	html += `</ol>`
	encoded, _ := json.Marshal(html)
	var assigned string
	if err := session.evalJSON(ctx, "document.body.innerHTML = "+string(encoded), &assigned); err != nil {
		t.Fatal(err)
	}
	var page webPageState
	if err := session.evalJSON(ctx, jsInspectState, &page); err != nil || page.SelfID != "111111111111111111" {
		t.Fatalf("self identity = %q, err = %v", page.SelfID, err)
	}
	var messages []webDOMMessage
	if err := session.evalJSON(ctx, jsReadMessages, &messages); err != nil {
		t.Fatal(err)
	}
	// FEN-795: the older rendered ones come too, marked Old (kept in the
	// external history only), with their author.
	if len(messages) != 14 || !messages[0].Old || !messages[1].Old || messages[2].Old || messages[0].AuthorID != page.SelfID {
		t.Fatalf("older messages not marked: %+v", messages)
	}
	messages = messages[2:]
	if len(messages) != 12 || messages[0].AuthorID != page.SelfID || messages[10].AuthorID != page.SelfID || !messages[11].Bot || messages[11].AuthorID != "222222222222222222" || len(messages[11].ImageDescriptions) != 1 || messages[11].ImageDescriptions[0] != "Screenshot description" {
		t.Fatalf("grouped messages lost author identity: %+v", messages)
	}
}

func TestWebSeenStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dm-seen.json")
	st := loadWebSeen(path)
	if st.Initialized || len(st.SeenIDs) != 0 {
		t.Fatalf("expected empty initial state, got %+v", st)
	}
	st.Initialized = true
	st.SeenIDs = []string{"111111111111111111", "222222222222222222"}
	if err := saveWebSeen(path, st); err != nil {
		t.Fatal(err)
	}
	again := loadWebSeen(path)
	if !again.Initialized || len(again.SeenIDs) != 2 || again.SeenIDs[1] != "222222222222222222" {
		t.Fatalf("unexpected loaded state: %+v", again)
	}
}

func TestSessionExpiredEventAndPersonalDMDetail(t *testing.T) {
	ev := sessionExpiredEvent(time.Date(2026, 12, 2, 5, 0, 0, 0, time.UTC))
	if ev.Key != "discord-web-session-expired-2026-12-02" || ev.Data.Kind != "session_expired" {
		t.Fatalf("unexpected expired event: %+v", ev)
	}

	dm := buildEvent(MessageData{
		Source:      "discord_web",
		Kind:        "personal_dm",
		MessageID:   "444444444444444444",
		ChannelID:   "222222222222222222",
		ChannelName: "Guanlan",
		AuthorName:  "Guanlan",
		Link:        "https://discord.com/channels/@me/222222222222222222/444444444444444444",
	}, "What happens when the Mac lid is closed?")
	if dm.Data.ReadOnly || !strings.Contains(dm.Detail, "reply directly as the user") {
		t.Fatalf("expected direct-reply guidance in personal DM event:\n%s", dm.Detail)
	}
}

func TestProfileLockPreventsConcurrentAccess(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	unlock, err := lockProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := lockProfile(profile); err == nil {
		t.Fatal("expected second concurrent lockProfile to fail")
	}
}

func TestImportWebProfileSkipsTransientLocksAndSetsPermissions(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst", "chromium-profile")

	if err := os.MkdirAll(filepath.Join(src, "Default", "Local Storage", "leveldb"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "Default", "Cookies"), []byte("cookie-bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "Default", "Local Storage", "leveldb", "000001.ldb"), []byte("ldb"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, skip := range []string{"SingletonLock", "SingletonCookie", "DevToolsActivePort", "LOCK"} {
		if err := os.WriteFile(filepath.Join(src, skip), []byte("transient"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-populate dst with a stale file that should be replaced cleanly.
	if err := os.MkdirAll(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "stale.txt"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := ImportWebProfile(src, dst); err != nil {
		t.Fatalf("ImportWebProfile failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dst, "Default", "Cookies"))
	if err != nil || string(got) != "cookie-bytes" {
		t.Fatalf("expected copied Cookies, got %q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(dst, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected stale file to be removed, err=%v", err)
	}
	for _, skip := range []string{"SingletonLock", "SingletonCookie", "DevToolsActivePort", "LOCK"} {
		if _, err := os.Stat(filepath.Join(dst, skip)); !os.IsNotExist(err) {
			t.Fatalf("expected transient entry %s to be skipped, err=%v", skip, err)
		}
	}
	info, err := os.Stat(filepath.Join(dst, "Default", "Cookies"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("expected 0600 file perm, got %o", perm)
	}
}

func TestUpdateWatcherConnectionTransitions(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home, Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	w := board.Watcher{
		Name:       "discord-personal-dm",
		Title:      "Discord personal DMs",
		What:       "Read-only personal DM keep-alive",
		Connection: "reauth",
		Watch:      board.WatchSource{Kind: board.WatchScript, Run: "fennec-terminal discord web-poll"},
		Every:      board.Span(5 * time.Minute),
		Wake:       board.WakeRule{On: board.WakeFire, Note: "Notify user on new DM"},
	}
	if err := w.Normalize(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ProposeWatcher(project.ID, "create", w, "Create Discord DM watcher", 0); err != nil {
		t.Fatal(err)
	}

	updateWatcherConnection(home, project.ID, "discord-personal-dm", "connected", "Personal DMs connected")
	wf, err := store.Watchers(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := wf.Find("discord-personal-dm")
	if got == nil || got.Connection != "connected" || got.ConnectionNote != "Personal DMs connected" {
		t.Fatalf("expected connected state, got %+v", got)
	}

	updateWatcherConnection(home, project.ID, "discord-personal-dm", "reauth", "Discord Web session expired; re-login required")
	wf, err = store.Watchers(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	got = wf.Find("discord-personal-dm")
	if got == nil || got.Connection != "reauth" || !strings.Contains(got.ConnectionNote, "expired") {
		t.Fatalf("expected reauth state, got %+v", got)
	}
}

func TestQueryCDPUnixSocketAndCollectWatchers(t *testing.T) {
	if got := collectWatchers("a", []string{"b", "a", " ", "c"}); len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("unexpected collectWatchers: %v", got)
	}

	sockPath := filepath.Join(t.TempDir(), "service.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/cdp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"port":45123,"ws_url":"ws://127.0.0.1:45123/devtools/browser/test"}`))
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	info, err := queryCDPUnixSocket(context.Background(), sockPath)
	if err != nil {
		t.Fatalf("queryCDPUnixSocket failed: %v", err)
	}
	if info.Port != 45123 || info.WSURL != "ws://127.0.0.1:45123/devtools/browser/test" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestWebSendValidationAndURL(t *testing.T) {
	if got := webChannelURL("", "1576185850260226080"); got != "https://discord.com/channels/@me/1576185850260226080" {
		t.Fatalf("unexpected DM url: %s", got)
	}
	if got := webChannelURL("1501412015074312242", "1576185850260226080"); got != "https://discord.com/channels/1501412015074312242/1576185850260226080" {
		t.Fatalf("unexpected guild url: %s", got)
	}
	if _, err := WebSend(context.Background(), WebSendOptions{ChannelID: "bad", Text: "hi"}, nil); err == nil {
		t.Fatal("expected error for invalid channel_id")
	}
	if _, err := WebSend(context.Background(), WebSendOptions{ChannelID: "1576185850260226080", Text: "   "}, nil); err == nil {
		t.Fatal("expected error for empty text")
	}
	if _, err := WebSend(context.Background(), WebSendOptions{ChannelID: "1576185850260226080", ReplyTo: "bad", Text: "hi"}, nil); err == nil {
		t.Fatal("expected error for invalid reply_to")
	}
}
