package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// FEN-749: a thread's session starts with its project's labels, so no
// listing sees it outside every project; a sign-in terminal is marked; any
// other label asked for is dropped.
func TestLaunchPutsThreadLabelsOnTheTerminalAtStart(t *testing.T) {
	var launched [][]string
	backend := &LocalRuntime{Home: t.TempDir(), Lookup: func(string) (string, error) { return "/usr/bin/codex", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "ls" {
			return []byte(`{"terminals":[]}`), nil
		}
		launched = append(launched, append([]string{}, args...))
		return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
	}}
	labels := func(args []string) map[string]string {
		out := map[string]string{}
		for i := 0; i+1 < len(args) && args[i] != "--"; i++ {
			if args[i] == "--label" {
				key, value, _ := strings.Cut(args[i+1], "=")
				out[key] = value
			}
		}
		return out
	}
	thread := LocalLaunch{ID: strings.Repeat("a", 32), Agent: "codex", LocalDirectory: "/", Device: "1234abcd", Labels: map[string]string{"fennec.project": "fennec-c98514", "fennec.request": "749", "fennec.session": "other", "where": "x"}}
	if _, err := backend.Launch(context.Background(), thread); err != nil {
		t.Fatal(err)
	}
	got := labels(launched[0])
	if got["fennec.project"] != "fennec-c98514" || got["fennec.request"] != "749" || got["fennec.session"] != thread.ID || got["fennec.agent"] != "codex" {
		t.Fatalf("thread labels %v", got)
	}
	if _, ok := got["where"]; ok || got[LoginLabel] != "" {
		t.Fatalf("unexpected labels %v", got)
	}
	standalone := LocalLaunch{ID: strings.Repeat("b", 32), Agent: "codex", LocalDirectory: "/", Device: "1234abcd"}
	if _, err := backend.Launch(context.Background(), standalone); err != nil {
		t.Fatal(err)
	}
	if got := labels(launched[1]); got["fennec.project"] != "" || got["fennec.request"] != "" || len(got) != 2 {
		t.Fatalf("standalone labels %v", got)
	}
	if got := launchLabels(LocalLaunch{ID: "x", Agent: "codex", NativeLogin: true}); got[LoginLabel] != "1" {
		t.Fatalf("sign-in labels %v", got)
	}
	if got := launchLabels(LocalLaunch{ID: "x", Agent: "codex", Background: true}); got[BackgroundLabel] != "1" || got[LoginLabel] != "" {
		t.Fatalf("background labels %v", got)
	}
}
