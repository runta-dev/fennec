package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestParseListedArtifactsFiltersProtectedAndBooted(t *testing.T) {
	raw := strings.Join([]string{
		"worktree\t/Users/shiqi/repos/runta-dev/fennec-fen797",
		"worktree\t/Users/shiqi/repos/runta-dev/fennec-build",
		"cache\t/Users/shiqi/.cache/fen581",
		"cache\t/Users/shiqi/.cache/fen639",
		"tmp\t/private/tmp/fen769-dd",
		"buildexec\t/Users/shiqi/.cache/fennec/build/fennec-fen806-c5106452f5",
		"SIM_JSON_BEGIN",
		`{"devices":{"iOS-27-2":[
			{"udid":"UDID-SHUT","name":"FEN-802-tests-1","state":"Shutdown"},
			{"udid":"UDID-BOOT","name":"FEN828 Tests","state":"Booted"},
			{"udid":"UDID-STD","name":"iPhone 18 Pro","state":"Shutdown"}
		]}}`,
		"SIM_JSON_END",
	}, "\n")
	got := parseListedArtifacts(raw)
	if len(got) != 5 {
		t.Fatalf("got %d artifacts, want 5: %+v", len(got), got)
	}
	wantThreads := map[string]int{
		"worktree:/Users/shiqi/repos/runta-dev/fennec-fen797":                 797,
		"cache:/Users/shiqi/.cache/fen639":                                    639,
		"tmp:/private/tmp/fen769-dd":                                          769,
		"buildexec:/Users/shiqi/.cache/fennec/build/fennec-fen806-c5106452f5": 806,
		"sim:UDID-SHUT":                                                       802,
	}
	for _, a := range got {
		k := a.Kind + ":" + a.Target
		if wantThreads[k] != a.Thread {
			t.Fatalf("unexpected artifact %+v", a)
		}
		delete(wantThreads, k)
	}
	if len(wantThreads) != 0 {
		t.Fatalf("missing artifacts: %+v", wantThreads)
	}
}

func TestSweepArtifactsRemovesOnlyEndedPastGrace(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, utc8)
	oldDone := now.Add(-2 * time.Hour).Format(time.RFC3339)
	recentDone := now.Add(-5 * time.Minute).Format(time.RFC3339)

	var cleanedScript string
	s := sweeper{
		ssh:      []string{"ssh", "shiqis-jarvis"},
		terminal: "fennec-terminal",
		project:  "fennec-c98514",
		prefix:   "FEN",
		run: func(name string, args ...string) (string, error) {
			if name == "ssh" {
				cmd := args[len(args)-1]
				if strings.Contains(cmd, "SIM_JSON_BEGIN") {
					return strings.Join([]string{
						"worktree\t/Users/shiqi/repos/runta-dev/fennec-fen797",
						"cache\t/Users/shiqi/.cache/fen828",
						"cache\t/Users/shiqi/.cache/fen849",
						"SIM_JSON_BEGIN",
						`{"devices":{"iOS-27-2":[{"udid":"UDID-797","name":"FEN-797","state":"Shutdown"}]}}`,
						"SIM_JSON_END",
					}, "\n"), nil
				}
				cleanedScript = cmd
				return "removed worktree /Users/shiqi/repos/runta-dev/fennec-fen797 (FEN-797)\n", nil
			}
			if name == "fennec-terminal" {
				num := args[len(args)-1]
				switch num {
				case "797":
					return fmt.Sprintf(`{"number":797,"runs":[{"state":"resolved","finished":"%s"}]}`, oldDone), nil
				case "828":
					return `{"number":828,"runs":[{"state":"running"}]}`, nil
				case "849":
					return fmt.Sprintf(`{"number":849,"runs":[{"state":"resolved","finished":"%s"}]}`, recentDone), nil
				}
			}
			return "", fmt.Errorf("unexpected command: %s %v", name, args)
		},
	}

	if err := s.sweepArtifacts(now, 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cleanedScript, "/Users/shiqi/repos/runta-dev/fennec-fen797") ||
		!strings.Contains(cleanedScript, "UDID-797") {
		t.Fatalf("expected ended FEN-797 worktree and simulator to be cleaned, got:\n%s", cleanedScript)
	}
	if strings.Contains(cleanedScript, "fen828") {
		t.Fatalf("running thread FEN-828 must not be cleaned:\n%s", cleanedScript)
	}
	if strings.Contains(cleanedScript, "fen849") {
		t.Fatalf("recently finished thread FEN-849 within grace must not be cleaned:\n%s", cleanedScript)
	}
}
