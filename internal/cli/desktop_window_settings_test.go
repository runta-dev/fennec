package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopWindowSettingsAreIndependent(t *testing.T) {
	home := t.TempDir()
	menu := newDesktopSettings(home)
	if _, err := menu.set(false)(context.Background(), json.RawMessage(`{"theme":"light","language":"en-US"}`)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(menu.path)
	if err != nil {
		t.Fatal(err)
	}
	window := newDesktopWindowSettings(home)
	if _, err = window.set(context.Background(), json.RawMessage(`{"theme":"dark","language":"zh-CN","font_size":16}`)); err != nil {
		t.Fatal(err)
	}
	loaded := newDesktopWindowSettings(home).get()
	if loaded.Theme != "dark" || loaded.Language != "zh-CN" || loaded.FontSize != 16 {
		t.Fatal(loaded)
	}
	after, err := os.ReadFile(menu.path)
	if err != nil || string(before) != string(after) {
		t.Fatal("desktop preferences changed menu bar settings")
	}
	if _, err = window.set(context.Background(), json.RawMessage(`{"magpie":false}`)); err == nil {
		t.Fatal("accepted a menu bar setting in the app namespace")
	}
	if _, err = window.set(context.Background(), json.RawMessage(`{"font_size":999}`)); err == nil {
		t.Fatal("accepted invalid font size")
	}
	if _, err = window.set(context.Background(), json.RawMessage(`{"expected_revision":0,"theme":"light"}`)); err == nil {
		t.Fatal("accepted stale write")
	}
	if newDesktopWindowSettings(home).get() != loaded {
		t.Fatal("failed write changed preferences")
	}
}

func TestSidebarWidthPersistsWithoutResettingExistingPreferences(t *testing.T) {
	home := t.TempDir()
	s := newDesktopWindowSettings(home)
	if s.get().SidebarWidth != 252 {
		t.Fatal(s.get())
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"sidebar_width":360,"theme":"dark"}`)); err != nil {
		t.Fatal(err)
	}
	loaded := newDesktopWindowSettings(home).get()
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
	old := newDesktopWindowSettings(home).get()
	if old.SidebarWidth != 252 || old.Theme != "dark" || old.FontSize != 16 {
		t.Fatal("old preferences were reset", old)
	}
}

func TestQueueWidthPersistsAndZeroMeansAutomatic(t *testing.T) {
	home := t.TempDir()
	s := newDesktopWindowSettings(home)
	if s.get().QueueWidth != 0 {
		t.Fatal(s.get())
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"queue_width":420}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := newDesktopWindowSettings(home).get(); loaded.QueueWidth != 420 || loaded.SidebarWidth != 252 {
		t.Fatal(loaded)
	}
	for _, body := range []string{`{"queue_width":239}`, `{"queue_width":721}`, `{"queue_width":-1}`} {
		if _, err := s.set(context.Background(), json.RawMessage(body)); err == nil {
			t.Fatal("invalid queue width accepted", body)
		}
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"queue_width":0}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := newDesktopWindowSettings(home).get(); loaded.QueueWidth != 0 {
		t.Fatal(loaded)
	}
}

// FEN-89: Fennec Terminal starts dark; the menu bar keeps following the system.
func TestDesktopWindowDefaultsToDarkWhileMenuBarFollowsSystem(t *testing.T) {
	home := t.TempDir()
	if got := newDesktopWindowSettings(home).get().Theme; got != "dark" {
		t.Fatal("desktop default theme", got)
	}
	if got := newDesktopSettings(home).value.Theme; got != "system" {
		t.Fatal("menu bar default theme", got)
	}
	if err := os.WriteFile(newDesktopWindowSettings(home).path, []byte(`{"theme":"system"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := newDesktopWindowSettings(home).get().Theme; got != "system" {
		t.Fatal("saved choice was overridden", got)
	}
}

func TestRailWidthPersistsAndZeroMeansDefault(t *testing.T) {
	home := t.TempDir()
	s := newDesktopWindowSettings(home)
	if s.get().RailWidth != 0 {
		t.Fatal(s.get())
	}
	if _, err := s.set(context.Background(), json.RawMessage(`{"rail_width":300}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := newDesktopWindowSettings(home).get(); loaded.RailWidth != 300 || loaded.QueueWidth != 0 {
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
	if loaded := newDesktopWindowSettings(home).get(); loaded.RailWidth != 0 {
		t.Fatal(loaded)
	}
}

// FEN-378: a width dragged before the default became Grok Bot's 280 is
// dropped once, even one now below the minimum, without resetting the rest;
// one dragged since is kept.
func TestRailWidthSavedAgainstOldDefaultIsDropped(t *testing.T) {
	home := t.TempDir()
	s := newDesktopWindowSettings(home)
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{
		`{"theme":"light","queue_width":330,"rail_width":345}`,
		`{"theme":"light","queue_width":330,"rail_width":200}`,
		`{"theme":"light","queue_width":330,"rail_width":0,"rail_default":280}`,
		`{"theme":"light","queue_width":330,"rail_width":300,"rail_default":280}`,
	} {
		if err := os.WriteFile(s.path, []byte(old), 0600); err != nil {
			t.Fatal(err)
		}
		loaded := newDesktopWindowSettings(home).get()
		if loaded.RailWidth != 0 || loaded.RailDefault != desktopRailDefault || loaded.Theme != "light" || loaded.QueueWidth != 330 {
			t.Fatal(old, loaded)
		}
	}
	if _, err := newDesktopWindowSettings(home).set(context.Background(), json.RawMessage(`{"rail_width":345}`)); err != nil {
		t.Fatal(err)
	}
	if loaded := newDesktopWindowSettings(home).get(); loaded.RailWidth != 345 || loaded.Theme != "light" {
		t.Fatal(loaded)
	}
}
