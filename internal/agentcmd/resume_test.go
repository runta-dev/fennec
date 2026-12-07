package agentcmd

import "testing"

func TestResumeKeepsExplicitIdentityAndPolicy(t *testing.T) {
	for protocol, expected := range map[string]string{"codex": "thread/resume", "acp": "session/load", "zcode": "session/resume"} {
		original := map[string]any{"sandbox": "read-only", "model": "old", "titleGenerationEnabled": false}
		method, params := SessionRequest(protocol, "native-id", original)
		if method != expected || params["sandbox"] != "read-only" {
			t.Fatal("resume lost policy")
		}
		if protocol == "zcode" && params["model"] != nil {
			t.Fatal("resume replaced native model")
		}
		if original["model"] != "old" {
			t.Fatal("resume mutated caller configuration")
		}
	}
	if _, err := ClaudeResume("--continue"); err == nil {
		t.Fatal("unscoped resume accepted")
	}
	args, err := ClaudeResume("11111111-2222-4333-8444-555555555555")
	if err != nil || len(args) != 2 || args[0] != "--resume" {
		t.Fatal("native Claude resume unavailable", err)
	}
}
