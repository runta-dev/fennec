package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// windowSettings is the Desktop window's settings over the shared ones, as
// the daemon builds them (in the daemon both use one shared instance).
func windowSettings(home string) *desktopWindowSettings {
	return newDesktopWindowSettings(home, newDesktopSettings(home))
}

// FEN-588: the menu bar and the Desktop window have one Appearance and one
// Language, saved in settings.json; a change on either side is the other's.
func TestDesktopAndMenuBarShareAppearanceAndLanguage(t *testing.T) {
	home := t.TempDir()
	menu := newDesktopSettings(home)
	window := newDesktopWindowSettings(home, menu)
	if _, err := menu.set(false)(context.Background(), json.RawMessage(`{"theme":"light","language":"en-US"}`)); err != nil {
		t.Fatal(err)
	}
	if got := window.get(); got.Theme != "light" || got.Language != "en-US" {
		t.Fatal("desktop window missed the menu bar's change", got)
	}
	if _, err := window.set(context.Background(), json.RawMessage(`{"theme":"dark","language":"zh-CN","font_size":16}`)); err != nil {
		t.Fatal(err)
	}
	if got := menu.snapshot().(desktopPreferences); got.Theme != "dark" || got.Language != "zh-CN" {
		t.Fatal("menu bar missed the desktop window's change", got)
	}
	loaded := windowSettings(home).get()
	if loaded.Theme != "dark" || loaded.Language != "zh-CN" || loaded.FontSize != 16 {
		t.Fatal(loaded)
	}
	raw, err := os.ReadFile(window.path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if json.Unmarshal(raw, &file) != nil || file["theme"] != nil || file["language"] != nil {
		t.Fatalf("desktop-settings.json keeps its own appearance or language: %s", raw)
	}
	for _, body := range []string{`{"magpie":false}`, `{"font_size":999}`, `{"theme":"blue"}`, `{"language":"fr"}`} {
		if _, err = window.set(context.Background(), json.RawMessage(body)); err == nil {
			t.Fatal("accepted", body)
		}
	}
	if _, err = window.set(context.Background(), json.RawMessage(`{"expected_revision":0,"theme":"light"}`)); err == nil {
		t.Fatal("accepted stale write")
	}
	if windowSettings(home).get() != loaded {
		t.Fatal("failed write changed preferences")
	}
	// A menu bar change moves the window's revision, so the window's next
	// write against the old one is refused instead of undoing it.
	before := window.get().Revision
	if _, err = menu.set(false)(context.Background(), json.RawMessage(`{"language":"system"}`)); err != nil {
		t.Fatal(err)
	}
	if window.get().Revision == before {
		t.Fatal("menu bar change did not move the window's revision")
	}
	if _, err = window.set(context.Background(), json.RawMessage(fmt.Sprintf(`{"expected_revision":%d,"language":"zh-CN"}`, before))); err == nil {
		t.Fatal("stale window write undid the menu bar's change")
	}
}

// FEN-588: desktop.settings.watch answers as soon as either side changes,
// and after the wait with the same settings when nothing did.
func TestDesktopSettingsWatchWakesOnMenuBarChange(t *testing.T) {
	home := t.TempDir()
	menu := newDesktopSettings(home)
	window := newDesktopWindowSettings(home, menu)
	revision := window.get().Revision
	previous := desktopSettingsWait
	desktopSettingsWait = 50 * time.Millisecond
	t.Cleanup(func() { desktopSettingsWait = previous })
	got, err := window.watch(context.Background(), json.RawMessage(fmt.Sprintf(`{"revision":%d}`, revision)))
	if err != nil || got.(desktopWindowPreferences).Revision != revision {
		t.Fatal("idle watch", got, err)
	}
	desktopSettingsWait = 10 * time.Second
	done := make(chan desktopWindowPreferences, 1)
	go func() {
		got, _ := window.watch(context.Background(), json.RawMessage(fmt.Sprintf(`{"revision":%d}`, revision)))
		done <- got.(desktopWindowPreferences)
	}()
	time.Sleep(20 * time.Millisecond)
	if _, err := menu.set(false)(context.Background(), json.RawMessage(`{"theme":"light"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.Theme != "light" || got.Revision == revision {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watch did not wake on the menu bar's change")
	}
	revision = window.get().Revision
	go func() {
		got, _ := window.watch(context.Background(), json.RawMessage(fmt.Sprintf(`{"revision":%d}`, revision)))
		done <- got.(desktopWindowPreferences)
	}()
	time.Sleep(20 * time.Millisecond)
	if _, err := window.set(context.Background(), json.RawMessage(`{"font_size":15}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.FontSize != 15 {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watch did not wake on the window's change")
	}
}

// FEN-588: the Desktop window's earlier Appearance and Language move into
// the shared settings once; where they differ from the menu bar's, the
// Desktop window's win. Without a Desktop file the menu bar's choice stays.
func TestShareAppearanceMigratesDesktopChoice(t *testing.T) {
	write := func(home, name, body string) {
		dir := filepath.Join(home, ".config/fennec")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	write(home, "settings.json", `{"revision":4,"theme":"system","language":"en-US","initialized":true}`)
	write(home, "desktop-settings.json", `{"revision":7,"theme":"dark","language":"zh-CN","font_size":15}`)
	menu := newDesktopSettings(home)
	if err := menu.shareAppearance(home); err != nil {
		t.Fatal(err)
	}
	if got := newDesktopSettings(home).value; got.Theme != "dark" || got.Language != "zh-CN" || !got.SharedAppearance || !got.Initialized {
		t.Fatal("desktop choice did not win", got)
	}
	if got := windowSettings(home).get(); got.Theme != "dark" || got.Language != "zh-CN" || got.FontSize != 15 {
		t.Fatal(got)
	}
	// Once moved, a later menu bar choice is not overwritten again.
	if _, err := menu.set(false)(context.Background(), json.RawMessage(`{"theme":"light"}`)); err != nil {
		t.Fatal(err)
	}
	if err := newDesktopSettings(home).shareAppearance(home); err != nil {
		t.Fatal(err)
	}
	if got := newDesktopSettings(home).value.Theme; got != "light" {
		t.Fatal("migration ran twice", got)
	}

	menuOnly := t.TempDir()
	write(menuOnly, "settings.json", `{"revision":2,"theme":"light","language":"ja","initialized":true}`)
	if err := newDesktopSettings(menuOnly).shareAppearance(menuOnly); err != nil {
		t.Fatal(err)
	}
	if got := newDesktopSettings(menuOnly).value; got.Theme != "light" || got.Language != "ja" || !got.SharedAppearance {
		t.Fatal("menu bar choice lost without a desktop file", got)
	}
}

func TestSidebarWidthPersistsWithoutResettingExistingPreferences(t *testing.T) {
	home := t.TempDir()
	s := windowSettings(home)
	if s.get().SidebarWidth != 252 {
		t.Fatal(s.get())
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"sidebar_width":360,"theme":"dark"}`)); err != nil {
		t.Fatal(err)
	}
	loaded := windowSettings(home).get()
	if loaded.SidebarWidth != 360 || loaded.Theme != "dark" {
		t.Fatal(loaded)
	}
	for _, body := range []string{`{"sidebar_width":179}`, `{"sidebar_width":481}`} {
		if _, err := s.set(context.Background(), json.RawMessage(body)); err == nil {
			t.Fatal("invalid width accepted")
		}
	}
	if s.get() != loaded {
		t.Fatal("rejected resize changed preferences")
	}
	if err := os.WriteFile(s.path, []byte(`{"theme":"dark","font_size":16}`), 0600); err != nil {
		t.Fatal(err)
	}
	old := windowSettings(home).get()
	if old.SidebarWidth != 252 || old.FontSize != 16 {
		t.Fatal("old preferences were reset", old)
	}
}

func TestListWidthPersistsAndZeroMeansAutomatic(t *testing.T) {
	home := t.TempDir()
	s := windowSettings(home)
	if s.get().ListWidth != 0 {
		t.Fatal(s.get())
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"list_width":420}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := windowSettings(home).get(); loaded.ListWidth != 420 || loaded.SidebarWidth != 252 {
		t.Fatal(loaded)
	}
	for _, body := range []string{`{"list_width":239}`, `{"list_width":721}`, `{"list_width":-1}`} {
		if _, err := s.set(context.Background(), json.RawMessage(body)); err == nil {
			t.Fatal("invalid list width accepted", body)
		}
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"list_width":0}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := windowSettings(home).get(); loaded.ListWidth != 0 {
		t.Fatal(loaded)
	}
}

// FEN-793: Desktop starts dark while the menu bar keeps following the system.
// Saving any Appearance choice, including system, replaces Desktop's default.
func TestDesktopDefaultsToDarkWithoutOverwritingSavedTheme(t *testing.T) {
	home := t.TempDir()
	menu := newDesktopSettings(home)
	if err := menu.shareAppearance(home); err != nil {
		t.Fatal(err)
	}
	if got := menu.snapshot().(desktopPreferences); got.Theme != "system" || got.ThemeSet || got.Language != "system" {
		t.Fatal("menu bar defaults", got)
	}
	if got := newDesktopWindowSettings(home, menu).get(); got.Theme != "dark" || got.Language != "system" {
		t.Fatal("desktop defaults", got)
	}
	if _, err := menu.set(true)(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if got := windowSettings(home); got.get().Theme != "dark" || got.shared.value.ThemeSet {
		t.Fatal("empty first-run import became an explicit theme", got.get())
	}

	for _, theme := range []string{"light", "system", "dark"} {
		t.Run(theme, func(t *testing.T) {
			home := t.TempDir()
			menu := newDesktopSettings(home)
			if _, err := menu.set(false)(context.Background(), json.RawMessage(`{"theme":"`+theme+`"}`)); err != nil {
				t.Fatal(err)
			}
			if got := windowSettings(home).get().Theme; got != theme {
				t.Fatal("saved theme was overridden", got)
			}
			if got := newDesktopSettings(home).value; got.Theme != theme || !got.ThemeSet {
				t.Fatal("saved theme did not persist", got)
			}
		})
	}

	// Existing settings predate theme_set. Their theme is a saved choice, not
	// the new default, even when it is system or light.
	for _, theme := range []string{"light", "system"} {
		t.Run("legacy-"+theme, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, ".config/fennec")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			raw := `{"theme":"` + theme + `","language":"en-US","initialized":true}`
			if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := windowSettings(home).get().Theme; got != theme {
				t.Fatal("legacy saved theme was overridden", got)
			}
		})
	}
}

func TestRailWidthPersistsAndZeroMeansDefault(t *testing.T) {
	home := t.TempDir()
	s := windowSettings(home)
	if s.get().RailWidth != 0 {
		t.Fatal(s.get())
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"rail_width":300}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := windowSettings(home).get(); loaded.RailWidth != 300 || loaded.ListWidth != 0 {
		t.Fatal(loaded)
	}
	for _, body := range []string{`{"rail_width":239}`, `{"rail_width":401}`, `{"rail_width":-1}`} {
		if _, err := s.set(context.Background(), json.RawMessage(body)); err == nil {
			t.Fatal("invalid rail width accepted", body)
		}
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"rail_width":0}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := windowSettings(home).get(); loaded.RailWidth != 0 {
		t.Fatal(loaded)
	}
}

// FEN-378: a width dragged before the default became Grok Bot's 280 is
// dropped once, even one now below the minimum, without resetting the rest;
// one dragged since is kept.
func TestRailWidthSavedAgainstOldDefaultIsDropped(t *testing.T) {
	home := t.TempDir()
	s := windowSettings(home)
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{
		`{"theme":"light","list_width":330,"rail_width":345}`,
		`{"theme":"light","list_width":330,"rail_width":200}`,
		`{"theme":"light","list_width":330,"rail_width":0,"rail_default":280}`,
		`{"theme":"light","list_width":330,"rail_width":300,"rail_default":280}`,
	} {
		if err := os.WriteFile(s.path, []byte(old), 0600); err != nil {
			t.Fatal(err)
		}
		loaded := windowSettings(home).get()
		if loaded.RailWidth != 0 || loaded.RailDefault != desktopRailDefault || loaded.ListWidth != 330 {
			t.Fatal(old, loaded)
		}
	}
	if _, err := windowSettings(home).set(context.Background(), json.RawMessage(`{"rail_width":345}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := windowSettings(home).get(); loaded.RailWidth != 345 || loaded.ListWidth != 330 {
		t.Fatal(loaded)
	}
}

func TestSubagentsWidthPersistsIndependently(t *testing.T) {
	home := t.TempDir()
	s := windowSettings(home)
	for _, raw := range []string{`{"rail_width":300}`, `{"subagents_width":385}`} {
		if _, err := s.set(t.Context(), json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if p := windowSettings(home).get(); p.RailWidth != 300 || p.SubagentsWidth != 385 {
		t.Fatal(p)
	}
	for _, raw := range []string{`{"subagents_width":239}`, `{"subagents_width":401}`} {
		if _, err := s.set(t.Context(), json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err := s.set(t.Context(), json.RawMessage(`{"subagents_width":0}`)); err != nil {
		t.Fatal(err)
	}
	if p := windowSettings(home).get(); p.RailWidth != 300 || p.SubagentsWidth != 0 {
		t.Fatal(p)
	}
}
