package board

import (
	"strings"
	"testing"
)

func TestPromptsTellAgentToStartSignInOnMissingCredentials(t *testing.T) {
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
	for _, want := range []string{"Credentials:", "restore it yourself", "gh auth login --web", "device-code", "`fennec-terminal computer start`", "could not read Username", "Never ask for passwords or tokens", command + " form " + p.ID + " 1 claude green-leaf", command + " reply " + p.ID + " 1 claude green-leaf resolved", "the reply command below with you"} {
		if !strings.Contains(full, want) {
			t.Errorf("RunPrompt lacks %q", want)
		}
	}
	for _, banned := range []string{"STOP", "Do not run gh auth login", "never start a login"} {
		if strings.Contains(full, banned) {
			t.Errorf("RunPrompt still forbids sign-in: %q", banned)
		}
	}
	for name, got := range map[string]string{
		"FollowUpPrompt": FollowUpPrompt(p, r, command),
		"SteerPrompt":    SteerPrompt(p, r, []Message{{Author: "me", Body: "More."}}, command),
	} {
		for _, want := range []string{credentialHint, "start the sign-in yourself", "never ask for passwords or tokens"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, got)
			}
		}
	}
}
