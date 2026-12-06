package setup

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Applying a gateway route leaves every agent on the Magpie model it names
// (Kimi Code on its magpie/ route), and applying it again changes nothing.
func TestPropertyGatewayRouteScriptConvergesPerAgent(t *testing.T) {
	const fakeMagpie = `#!/bin/sh
agent=$1
[ "$2" = model ] || exit 2
f="$HOME/models/$agent"
if [ $# -eq 2 ]; then
 current=$(cat "$f" 2>/dev/null) || exit 1
 if [ "$agent" != kimi ] && [ -n "${FAKE_PREFIX:-}" ]; then current="magpie/$current"; fi
 printf '%s model %s\n' "$agent" "$current"
 exit 0
fi
printf '%s' "$3" > "$f"
echo "$agent" >> "$HOME/writes"
`
	proptest.Run(t, 24, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		for _, dir := range []string{".local/bin", "models"} {
			if err := os.MkdirAll(filepath.Join(home, dir), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(home, ".local/bin/magpie"), []byte(fakeMagpie), 0700); err != nil {
			t.Fatal(err)
		}
		route := GatewayRoute{Provider: strings.ToLower(proptest.Word(r, 8)), Model: proptest.Word(r, 6) + proptest.Pick(r, "", "-mini", ".5", ":free")}
		want := func(agent string) string {
			if agent == "kimi" {
				return "magpie/" + route.Provider + "/" + route.Model
			}
			return route.Provider + "/" + route.Model
		}
		for _, agent := range []string{"claude", "codex", "pi", "opencode", "kimi", "grok"} {
			if r.Intn(2) == 0 {
				continue
			}
			route.Agents = append(route.Agents, agent)
			switch r.Intn(3) {
			case 1:
				os.WriteFile(filepath.Join(home, "models", agent), []byte(want(agent)), 0600)
			case 2:
				os.WriteFile(filepath.Join(home, "models", agent), []byte(proptest.Pick(r, "magpie/", "")+"old/"+proptest.Word(r, 6)), 0600)
			}
		}
		if len(route.Agents) == 0 {
			route.Agents = []string{"kimi"}
		}
		script, err := gatewayRouteScript(route, true)
		if err != nil {
			t.Fatal(err)
		}
		prefix := proptest.Pick(r, "", "1")
		apply := func() {
			cmd := exec.Command("sh", "-s")
			cmd.Stdin = strings.NewReader(script)
			cmd.Env = append(os.Environ(), "HOME="+home, "FAKE_PREFIX="+prefix)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("route %+v: %v %s", route, err, out)
			}
		}
		apply()
		for _, agent := range route.Agents {
			if got, _ := os.ReadFile(filepath.Join(home, "models", agent)); string(got) != want(agent) {
				t.Fatalf("%s on %q, want %q", agent, got, want(agent))
			}
		}
		os.Remove(filepath.Join(home, "writes"))
		apply()
		if writes, err := os.ReadFile(filepath.Join(home, "writes")); err == nil {
			t.Fatalf("second apply rewrote %q", writes)
		}
	})
}
