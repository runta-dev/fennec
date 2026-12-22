package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type desktopWindowPreferences struct {
	NotificationSounds bool `json:"notification_sounds"`
	// NotificationSoundFile is the custom sound's copy in
	// ~/.config/fennec/sounds/ and NotificationSoundName the picked file's
	// name; both empty play the bundled fennec-task-done (FEN-1152).
	NotificationSoundFile string `json:"notification_sound_file"`
	NotificationSoundName string `json:"notification_sound_name"`
	Revision              uint64 `json:"revision"`
	// Theme and Language are the app's shared setting (settings.json, see
	// desktopPreferences): filled in for the Desktop window's reads, not
	// stored in desktop-settings.json since FEN-588.
	Theme        string `json:"theme,omitempty"`
	Language     string `json:"language,omitempty"`
	FontSize     int    `json:"font_size"`
	PaddingX     int    `json:"padding_x"`
	PaddingY     int    `json:"padding_y"`
	SidebarWidth int    `json:"sidebar_width"`
	// ListWidth is the request list; 0 means automatic.
	ListWidth int `json:"list_width"`
	// RailWidth is the sidebar dragged wider or narrower (FEN-304); 0 means
	// the default width.
	RailWidth      int `json:"rail_width"`
	SubagentsWidth int `json:"subagents_width"`
	// RailDefault is the default sidebar width RailWidth was dragged from.
	// When the default changes (FEN-378: 232 → Grok Bot's 280 → 320), a width
	// saved against an older one is dropped once, so the new default shows.
	RailDefault int `json:"rail_default"`
}

// desktopRailDefault is the desktop's default sidebar width (rail.rs
// RAIL_WIDTH); desktopRailMin and desktopRailMax bound a dragged one
// (rail_resize.rs). FEN-378: Grok Bot's 240–400; the default was Grok's
// 280, then 320 at the user's request.
const (
	desktopRailDefault = 320
	desktopRailMin     = 240
	desktopRailMax     = 400
)

type desktopWindowSettings struct {
	mu    sync.Mutex
	path  string
	value desktopWindowPreferences
	// shared holds Appearance and Language for the menu bar and this window.
	shared *desktopSettings
	// changed is closed and replaced after every saved window change.
	changed chan struct{}
}

func newDesktopWindowSettings(home string, shared *desktopSettings) *desktopWindowSettings {
	s := &desktopWindowSettings{path: filepath.Join(home, ".config/fennec/desktop-settings.json"), shared: shared, changed: make(chan struct{}), value: desktopWindowPreferences{NotificationSounds: true, FontSize: 14, PaddingX: 0, PaddingY: 0, SidebarWidth: 252, RailDefault: desktopRailDefault}}
	saved := s.value
	saved.RailDefault = 0
	if data, err := os.ReadFile(s.path); err == nil && json.Unmarshal(data, &saved) == nil {
		if saved.RailDefault != desktopRailDefault {
			saved.RailWidth, saved.RailDefault = 0, desktopRailDefault
		}
		saved.Theme, saved.Language = "", ""
		if !validDesktopSound(saved.NotificationSoundFile, saved.NotificationSoundName) {
			saved.NotificationSoundFile, saved.NotificationSoundName = "", ""
		}
		if validDesktopWindowPreferences(saved) {
			s.value = saved
		}
	}
	return s
}
func validDesktopWindowPreferences(p desktopWindowPreferences) bool {
	validRail := func(width int) bool {
		return width == 0 || width >= desktopRailMin && width <= desktopRailMax
	}
	return validDesktopSound(p.NotificationSoundFile, p.NotificationSoundName) && p.FontSize >= 8 && p.FontSize <= 32 && p.PaddingX >= 0 && p.PaddingX <= 32 && p.PaddingY >= 0 && p.PaddingY <= 32 && p.SidebarWidth >= 180 && p.SidebarWidth <= 480 && (p.ListWidth == 0 || p.ListWidth >= 240 && p.ListWidth <= 720) && validRail(p.RailWidth) && validRail(p.SubagentsWidth)
}
func (s *desktopWindowSettings) get() desktopWindowPreferences {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withShared(s.value)
}

// withShared fills in the shared Appearance and Language. The revision is
// the sum of both files' revisions, so a change on either side moves it.
func (s *desktopWindowSettings) withShared(p desktopWindowPreferences) desktopWindowPreferences {
	shared := s.shared.snapshot().(desktopPreferences)
	p.Theme, p.Language = shared.Theme, shared.Language
	if !shared.ThemeSet {
		p.Theme = "dark"
	}
	p.Revision += shared.Revision
	return p
}

// desktopSettingsWait bounds one desktop.settings.watch call, well inside the
// control socket's 30-second budget.
var desktopSettingsWait = 20 * time.Second

// watch answers once the settings' revision differs from the caller's (a
// change made here, in the menu bar, or by another client), or after
// desktopSettingsWait with the unchanged settings.
func (s *desktopWindowSettings) watch(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Revision uint64 `json:"revision"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &p) != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: "Check the settings"}
	}
	timer := time.NewTimer(desktopSettingsWait)
	defer timer.Stop()
	for {
		s.mu.Lock()
		own := s.changed
		s.mu.Unlock()
		shared := s.shared.watch()
		if current := s.get(); current.Revision != p.Revision {
			return current, nil
		}
		select {
		case <-own:
		case <-shared:
		case <-timer.C:
			return s.get(), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
func (s *desktopWindowSettings) set(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		NotificationSounds *bool `json:"notification_sounds"`
		// NotificationSoundSource is a file to copy in as the custom sound;
		// "" restores the default.
		NotificationSoundSource *string `json:"notification_sound_source"`
		ExpectedRevision        *uint64 `json:"expected_revision"`
		Theme                   *string `json:"theme"`
		Language                *string `json:"language"`
		FontSize                *int    `json:"font_size"`
		PaddingX                *int    `json:"padding_x"`
		PaddingY                *int    `json:"padding_y"`
		SidebarWidth            *int    `json:"sidebar_width"`
		ListWidth               *int    `json:"list_width"`
		RailWidth               *int    `json:"rail_width"`
		SubagentsWidth          *int    `json:"subagents_width"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, &control.Fault{Code: "invalid_params", Message: "Check the settings"}
	}
	// Copy a picked sound before taking the lock; an unused copy is pruned
	// by the next change.
	var soundFile, soundName string
	if p.NotificationSoundSource != nil && *p.NotificationSoundSource != "" {
		var err error
		if soundFile, soundName, err = importDesktopSound(desktopSoundsDir(s.path), *p.NotificationSoundSource); err != nil {
			return nil, &control.Fault{Code: "invalid_sound_file", Message: "Choose an MP3, WAV, M4A or AIFF file"}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ExpectedRevision != nil && *p.ExpectedRevision != s.withShared(s.value).Revision {
		return nil, &control.Fault{Code: "settings_changed", Message: "Settings changed"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.Theme != nil && *p.Theme != "system" && *p.Theme != "light" && *p.Theme != "dark" || p.Language != nil && !validAppLanguage(*p.Language) {
		return nil, &control.Fault{Code: "invalid_params", Message: "Check the settings"}
	}
	next := s.value
	if p.NotificationSounds != nil {
		next.NotificationSounds = *p.NotificationSounds
	}
	if p.NotificationSoundSource != nil {
		next.NotificationSoundFile, next.NotificationSoundName = soundFile, soundName
	}
	if p.FontSize != nil {
		next.FontSize = *p.FontSize
	}
	if p.PaddingX != nil {
		next.PaddingX = *p.PaddingX
	}
	if p.PaddingY != nil {
		next.PaddingY = *p.PaddingY
	}
	if p.SidebarWidth != nil {
		next.SidebarWidth = *p.SidebarWidth
	}
	if p.ListWidth != nil {
		next.ListWidth = *p.ListWidth
	}
	if p.RailWidth != nil {
		next.RailWidth = *p.RailWidth
	}
	if p.SubagentsWidth != nil {
		next.SubagentsWidth = *p.SubagentsWidth
	}
	if !validDesktopWindowPreferences(next) {
		return nil, &control.Fault{Code: "invalid_params", Message: "Check the settings"}
	}
	// Appearance and Language go to the shared settings, where the menu bar
	// reads them too.
	if p.Theme != nil || p.Language != nil {
		change := map[string]string{}
		if p.Theme != nil {
			change["theme"] = *p.Theme
		}
		if p.Language != nil {
			change["language"] = *p.Language
		}
		raw, _ := json.Marshal(change)
		if _, err := s.shared.update(ctx, raw, nil); err != nil {
			return nil, err
		}
	}
	if next == s.value {
		return s.withShared(s.value), nil
	}
	next.Revision++
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".desktop-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(next); err != nil {
		f.Close()
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = os.Rename(f.Name(), s.path); err != nil {
		return nil, err
	}
	s.value = next
	pruneDesktopSounds(desktopSoundsDir(s.path), next.NotificationSoundFile)
	close(s.changed)
	s.changed = make(chan struct{})
	return s.withShared(next), nil
}
func installDesktopWindowSettings(home string, c *controlplane.Controller, shared *desktopSettings) {
	installDesktopLayout(home, c)
	s := newDesktopWindowSettings(home, shared)
	installDesktopActivity(c)
	c.Additional["desktop.settings.get"] = func(context.Context, json.RawMessage) (any, error) { return s.get(), nil }
	c.Additional["desktop.settings.set"] = s.set
	c.Additional["desktop.settings.watch"] = s.watch
}
