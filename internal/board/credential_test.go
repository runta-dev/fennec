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
	command := "fennec-terminal thread"

	// A run on the Mac has no session AGENTS.md: it keeps the sign-in steps.
	r.RunLocation = "local"
	full := RunPrompt(p, r, command)
	for _, want := range []string{"Credentials:", "restore it yourself", "gh auth login --web", "device-code", "`fennec-terminal computer start`", "could not read Username", "Never ask for passwords or tokens", "never put a token in a message", "do not ssh/scp/probe hosts", "`" + ShortCommand + " form`", command + " reply " + p.ID + " 1 claude green-leaf resolved", "the reply command below with you"} {
		if !strings.Contains(full, want) {
			t.Errorf("RunPrompt lacks %q", want)
		}
	}
	// FEN-862: a cloud run's AGENTS.md (Authentication, Interactive websites)
	// carries the sign-in steps; the prompt keeps the rest.
	r.RunLocation = "cloud"
	cloud := RunPrompt(p, r, command)
	for _, want := range []string{"Credentials:", "restore it yourself as AGENTS.md's Authentication says", "sign-in link or one-time code", "a form (kind task) or a reply you", "Never ask for passwords or tokens", "never put a token in a message", "do not ssh/scp/probe hosts"} {
		if !strings.Contains(cloud, want) {
			t.Errorf("cloud RunPrompt lacks %q", want)
		}
	}
	for _, moved := range []string{"gh auth login --web", "device-code", "could not read Username"} {
		if strings.Contains(cloud, moved) {
			t.Errorf("cloud RunPrompt still carries %q", moved)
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
