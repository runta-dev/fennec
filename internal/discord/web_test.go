package discord

import (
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
		ReadOnly:    true,
	}, "What happens when the Mac lid is closed?")
	if !dm.Data.ReadOnly || !strings.Contains(dm.Detail, "read-only; do not auto-reply without user confirmation") {
		t.Fatalf("expected read-only warning in personal DM event:\n%s", dm.Detail)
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
