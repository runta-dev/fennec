package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fennec/internal/controlplane"
	"fennec/internal/desktoplayout"
)

// Links are a projection of the live snapshot, never saved with the layout.
// The stable tab ID survives regrouping and distinguishes reused addresses.
type desktopLayoutView struct {
	desktoplayout.State
	SessionLinks map[string]string `json:"session_links"`
}

func installDesktopLayout(home string, c *controlplane.Controller) {
	store := desktoplayout.New(home)
	c.Additional["desktop.layout"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var in desktoplayout.Input
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		state, err := store.Apply(in)
		if err != nil {
			return nil, err
		}
		links := make(map[string]string, len(in.Tabs))
		for _, tab := range in.Tabs {
			id := sha256.Sum256([]byte(tab.ID))
			links[tab.ID] = "fennec://session/open?id=" + hex.EncodeToString(id[:])
		}
		return desktopLayoutView{State: state, SessionLinks: links}, nil
	}
}
