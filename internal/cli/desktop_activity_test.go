package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"testing"
)

func TestDesktopNoticeSoundRespectsPreference(t *testing.T) {
	home := t.TempDir()
	c := &controlplane.Controller{Additional: map[string]control.Handler{}}
	installDesktopWindowSettings(home, c, newDesktopSettings(home))

	raw, err := c.Additional["desktop.settings.get"](context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prefs, ok := raw.(desktopWindowPreferences)
	if !ok || !prefs.NotificationSounds {
		t.Fatalf("default NotificationSounds = %+v, want true", raw)
	}

	if _, err := c.Additional["desktop.settings.set"](context.Background(), json.RawMessage(`{"notification_sounds":false}`)); err != nil {
		t.Fatal(err)
	}
	res, err := c.Additional["desktop.notice.sound"](context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := res.(map[string]any)
	if m["played"] != false {
		t.Fatalf("desktop.notice.sound with notification_sounds=false: %+v, want played=false", res)
	}
}
