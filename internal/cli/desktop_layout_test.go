package cli

import (
	"encoding/json"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/desktoplayout"
	"testing"
)

func TestDesktopSessionLinks(t *testing.T) {
	c := &controlplane.Controller{Additional: map[string]control.Handler{}}
	installDesktopLayout(t.TempDir(), c)
	links := func(tabs ...desktoplayout.Tab) map[string]string {
		t.Helper()
		raw, err := json.Marshal(desktoplayout.Input{Tabs: tabs})
		if err != nil {
			t.Fatal(err)
		}
		result, err := c.Additional["desktop.layout"](t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		return result.(desktopLayoutView).SessionLinks
	}

	tab := desktoplayout.Tab{ID: "test:beta:0", Key: "cloud:t2", Group: "test:beta:0"}
	const want = "fennec://session/open?id=3fcad76f2d9e80f2d5943acfbc7cd19ada59366c8cd8df65f37c3dae0a92e9a7"
	if got := links(tab)[tab.ID]; got != want {
		t.Fatalf("link = %q, want %q", got, want)
	}
	tab.Key, tab.Group = "cloud:t3", "other group"
	if got := links(tab)[tab.ID]; got != want {
		t.Fatal("the same session changed links after a regroup or reconnect")
	}
	for _, replacement := range []string{"other:beta:0", "local:beta:0", "test:beta:1", "test:alpha:0"} {
		tab.ID = replacement
		got := links(tab)
		if len(got) != 1 || got[replacement] == "" || got[replacement] == want {
			t.Fatalf("replacement %q inherited another session's link", replacement)
		}
	}
}
