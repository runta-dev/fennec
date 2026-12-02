package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/desktopactivity"
)

func installDesktopActivity(home string, c *controlplane.Controller, settings *desktopWindowSettings) {
	c.Additional["desktop.activity.update"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in desktopactivity.Input
		if json.Unmarshal(raw, &in) != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid terminal snapshot"}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return desktopactivity.Update(in), nil
	}
	// FEN-550: an owner agent message requested a notification sound.
	c.Additional["desktop.notice.sound"] = func(ctx context.Context, _ json.RawMessage) (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !settings.get().NotificationSounds {
			return map[string]any{"played": false}, nil
		}
		return map[string]any{"played": desktopactivity.Play(home)}, nil
	}
}
