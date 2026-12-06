package setup

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// An agent is offered for a new cloud session exactly when the cloud computer
// holds a sign-in of its own for it; unrelated files never make it ready.
func TestPropertyCloudAgentsOfferOnlySignedInAgents(t *testing.T) {
	t.Setenv("GROK_HOME", "")
	t.Setenv("CODEX_HOME", "")
	fixtures := map[string][2]string{
		"grok":  {".local/fennec/native/grok/auth.json", `{"xai::api_key":{"key":"fixture","auth_mode":"api_key"}}`},
		"codex": {".local/fennec/native/codex/auth.json", `{"OPENAI_API_KEY":"fixture"}`},
	}
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		signedIn := map[string]bool{}
		for agent, fixture := range fixtures {
			if r.Intn(2) == 0 {
				signedIn[agent] = true
				writeCloudAgentsPropertyFile(t, home, fixture[0], fixture[1])
			}
		}
		for i := 0; i < r.Intn(4); i++ {
			agent := proptest.Pick(r, CloudAgentIDs...)
			writeCloudAgentsPropertyFile(t, home, filepath.Join(".local/fennec/native", agent, "notes-"+proptest.Word(r, 6)+".txt"), proptest.Text(r, 40))
		}
		for agent, state := range CloudAgents(home) {
			if state.Ready != signedIn[agent] {
				t.Fatalf("%s ready=%v with sign-ins %v (%+v)", agent, state.Ready, signedIn, state)
			}
		}
	})
}

func writeCloudAgentsPropertyFile(t *testing.T, home, rel, content string) {
	t.Helper()
	path := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
