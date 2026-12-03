package launcher

import "testing"

func TestLocalQueryOnlyRecognizesStandaloneFlags(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"--help"}, {"-h"}} {
		if !LocalQuery(args) {
			t.Fatal(args)
		}
	}
	for _, args := range [][]string{nil, {"-p", "--help"}, {"--model", "--version"}, {"help with my code"}, {"--", "--help"}} {
		if LocalQuery(args) {
			t.Fatal("launch mistaken for query", args)
		}
	}
}

// FEN-773: Codex's app-server serves the Mac's desktop apps; its updater's
// `codex app-server daemon restart` became a cloud session every few minutes.
func TestLocalCommandKeepsCodexAppServerOnTheMac(t *testing.T) {
	for _, args := range [][]string{{"app-server", "daemon", "restart"}, {"app-server", "--listen", "stdio://"}} {
		if !LocalCommand("codex", args) {
			t.Fatal("sent to the cloud", args)
		}
	}
	for _, c := range []struct {
		agent string
		args  []string
	}{{"codex", nil}, {"codex", []string{"--", "app-server"}}, {"codex", []string{"fix the app-server"}}, {"claude", []string{"app-server"}}} {
		if LocalCommand(c.agent, c.args) {
			t.Fatal("run kept on the Mac", c)
		}
	}
}
