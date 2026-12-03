package discord

import (
	"context"
	"fennec/internal/board"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
	if dm.Data.ReadOnly || !strings.Contains(dm.Detail, "confirm with the user before replying") {
		t.Fatalf("expected confirmation guidance in personal DM event:\n%s", dm.Detail)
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
