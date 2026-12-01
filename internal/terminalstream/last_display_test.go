package terminalstream

import (
	cloudruntime "fennec/internal/runtime"
	"reflect"
	"testing"
)

func TestLastDisplayRemembersViewerColors(t *testing.T) {
	home := t.TempDir()
	if cloudruntime.LastDisplay(home) != nil {
		t.Fatal("no viewer yet must give no display")
	}
	RememberDisplay(home, &DisplayFacts{Foreground: "#00ff00", Background: "nonsense"})
	if cloudruntime.LastDisplay(home) != nil {
		t.Fatal("invalid colors must be ignored")
	}
	RememberDisplay(home, &DisplayFacts{Foreground: "#1f2328", Background: "#ffffff", Cursor: "#1f2328", CellWidth: 16, CellHeight: 34})
	want := map[string]any{"fg": "#1f2328", "bg": "#ffffff", "cursor": "#1f2328"}
	if got := cloudruntime.LastDisplay(home); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	RememberDisplay(home, &DisplayFacts{Foreground: "#ffffff", Background: "#282c34"})
	if got := cloudruntime.LastDisplay(home); got["bg"] != "#282c34" || got["cursor"] != nil {
		t.Fatalf("latest viewer must win: %v", got)
	}
}

// A theme switch arrives as color replies typed into the session; the next
// launch must start in the new theme (FEN-33).
func TestRememberRepliesFollowsThemeSwitch(t *testing.T) {
	home := t.TempDir()
	RememberDisplay(home, &DisplayFacts{Foreground: "#cdd6e4", Background: "#111720", Cursor: "#cdd6e4"})
	RememberReplies(home, []byte("plain typing, no colors"))
	if got := cloudruntime.LastDisplay(home); got["bg"] != "#111720" {
		t.Fatalf("ordinary input changed the colors: %v", got)
	}
	RememberReplies(home, []byte("\x1b]10;rgb:2525/2727/2c2c\x1b\\\x1b]11;rgb:ffff/ffff/ffff\x1b\\"))
	want := map[string]any{"fg": "#25272c", "bg": "#ffffff", "cursor": "#cdd6e4"}
	if got := cloudruntime.LastDisplay(home); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	RememberReplies(home, []byte("\x1b]11;rgb:11/17/20\x07"))
	if got := cloudruntime.LastDisplay(home); got["bg"] != "#111720" || got["fg"] != "#25272c" {
		t.Fatalf("a background-only reply keeps the foreground: %v", got)
	}
}
