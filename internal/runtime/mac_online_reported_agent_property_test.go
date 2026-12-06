package runtime

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A waiting agent session receives the mac-online event whichever name its
// agent reports in its own status, not only its fennec.agent name.
func TestPropertyMacOnlineReachesAgentsUnderTheirReportedNames(t *testing.T) {
	reported := map[string][]string{
		"claude": {"claude", "claude-code"},
		"cursor": {"cursor", "agent", "cursor-agent"},
		"grok":   {"grok", "grok-build"},
		"kimi":   {"kimi", "kimi-code", "kimicodecli"},
		"codex":  {"codex"},
		"pi":     {"pi"},
	}
	agents := []string{"claude", "cursor", "grok", "kimi", "codex", "pi"}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		agent := proptest.Pick(r, agents...)
		app := proptest.Pick(r, reported[agent]...)
		state := proptest.Pick(r, "idle", "working")
		status, _ := json.Marshal(map[string]string{"state": state, "app": app})
		session := fmt.Sprintf("%016x%016x", r.Uint64(), r.Uint64())
		terminal := LocalTerminal{Address: "t1", State: "live", Status: status, Labels: map[string]string{"fennec.session": session, "fennec.agent": agent, "fennec.mac_wait": "1"}}
		if sent := macOnlineSends(t, t.TempDir(), fmt.Sprintf("%08x", r.Uint32()), terminal); len(sent) != 1 {
			t.Fatalf("%s reporting %q while %s: mac-online sent to %v", agent, app, state, sent)
		}
	})
}
