package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/agent"
	"fennec/internal/agentcmd"
	"fennec/internal/proptest"
)

// Whatever was saved and whatever clients ask for, Magpie is on exactly
// when it is installed at the latest settings load, with no per-agent opt-outs.
func TestPropertyMagpieFollowsInstallationAcrossLoadsAndUpdates(t *testing.T) {
	var agents []string
	for _, id := range agent.CloudAgentIDs() {
		if !agentcmd.NativeOnly(id) {
			agents = append(agents, id)
		}
	}
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		installed := r.Intn(2) == 0
		settings := newDesktopSettingsWithMagpie(home, func() bool { return installed })
		for step := range 1 + r.Intn(6) {
			if r.Intn(3) == 0 {
				installed = r.Intn(2) == 0
				settings = newDesktopSettingsWithMagpie(home, func() bool { return installed })
			} else {
				raw := proptest.Pick(r,
					fmt.Sprintf(`{"magpie":%v}`, r.Intn(2) == 0),
					fmt.Sprintf(`{"magpie_agent":{"agent":%q,"enabled":%v}}`, proptest.Pick(r, agents...), r.Intn(2) == 0),
					fmt.Sprintf(`{"magpie":%v,"theme":"dark"}`, r.Intn(2) == 0))
				if _, err := settings.update(context.Background(), json.RawMessage(raw), func() error { return nil }); err != nil {
					t.Fatalf("update %s: %v", raw, err)
				}
			}
			prefs := settings.snapshot().(desktopPreferences)
			if prefs.Magpie != installed || len(prefs.MagpieOffAgents) != 0 {
				t.Fatalf("installed=%v at step %d: %+v", installed, step, prefs)
			}
		}
	})
}
