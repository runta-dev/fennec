package board

import (
	"strings"
	"testing"
)

func TestPromptsTellAgentToStopOnMissingCredentials(t *testing.T) {
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox", "green-leaf")}
	p, _ := store.CreateProject(Project{Name: "Thread"})
	r, _ := store.CreateRequest(p.ID, "me", "Push", "Push the branch.")
	store.Complete(p.ID, r.Number, "calm-fox", "claude", "Done", NeedsYou)
	r, err := store.FollowUp(p.ID, r.Number, "me", "And the tag.", nil)
	if err != nil {
		t.Fatal(err)
	}
	command := "fennec-terminal queue"

	full := RunPrompt(p, r, command)
	for _, want := range []string{"Credentials:", "STOP", "gh auth login", "device", "ssh", "`fennec-terminal computer`", "could not read Username", command + " reply " + p.ID + " 1 claude green-leaf you"} {
		if !strings.Contains(full, want) {
			t.Errorf("RunPrompt lacks %q", want)
		}
	}
	for name, got := range map[string]string{
		"FollowUpPrompt": FollowUpPrompt(p, r, command),
		"SteerPrompt":    SteerPrompt(p, r, []Message{{Author: "me", Body: "More."}}, command),
	} {
		for _, want := range []string{credentialHint, "stop and report with you", "login, device flow, ssh or computer use"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, got)
			}
		}
	}
}
