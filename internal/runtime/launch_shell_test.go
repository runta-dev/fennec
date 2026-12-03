package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// FEN-749: Desktop's Sessions + › Terminal starts the cloud account's login
// shell as a session, in its home folder, with no agent setup; a shell takes
// none of an agent's options.
func TestLaunchStartsALoginShellSession(t *testing.T) {
	home := t.TempDir()
	var launched []string
	backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { t.Fatal("a shell looks up no agent binary"); return "", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		launched = append([]string{}, args...)
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	if _, err := backend.Launch(context.Background(), LocalLaunch{ID: "quiet-pond", Agent: ShellAgent, LocalDirectory: "/", Device: "1234abcd"}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(launched, " ")
	if !strings.Contains(joined, "--cwd "+home+" ") || !strings.Contains(joined, "fennec.agent=shell") || !strings.HasSuffix(joined, " -l") {
		t.Fatalf("shell launch %q", joined)
	}
	for _, bad := range []LocalLaunch{
		{ID: "quiet-pond", Agent: ShellAgent, Device: "1234abcd", Arguments: []string{"-c", "x"}},
		{ID: "quiet-pond", Agent: ShellAgent, Device: "1234abcd", Prompt: "hi"},
		{ID: "quiet-pond", Agent: "bash", Device: "1234abcd"},
	} {
		if bad.Validate() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
