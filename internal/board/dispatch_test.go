package board

import (
	"strings"
	"testing"
)

func TestPromptsKeepResourceWaitsRunning(t *testing.T) {
	store, project, request := runningRequest(t)
	request, err := store.Complete(project.ID, request.Number, "calm-fox", "claude", "Initial response", NeedsYou)
	if err != nil {
		t.Fatal(err)
	}
	request, err = store.FollowUp(project.ID, request.Number, "me", "Continue verification", nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, prompt := range map[string]string{
		"full":     RunPrompt(project, request, "fennec-terminal thread"),
		"followup": FollowUpPrompt(project, request, "fennec-terminal thread"),
		"steer":    SteerPrompt(project, request, []Message{{Author: "me", Body: "Keep going"}}, "fennec-terminal thread"),
	} {
		want := "`" + ShortCommand + " progress`"
		if name != "full" {
			want = "fennec-terminal thread progress (stdin)"
		}
		for _, want := range []string{want, "environment recovers", "progress"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s prompt lacks %q:\n%s", name, want, prompt)
			}
		}
	}
}

func TestRunPromptNamesOnlyTheKnowledgeRoot(t *testing.T) {
	p := Project{ID: "this", Key: "THI", Name: "Fennec"}
	r := Request{Number: 29, Title: "Knowledge", Status: Working, Agent: "claude", Session: "s1",
		Messages: []Message{{ID: 1, Author: "jordan", Body: "Remember this."}}}
	prompt := RunPrompt(p, r, "fennec-terminal thread")
	for _, want := range []string{"~/.fen/board/projects/this/knowledge/", "OKF bundle", "asks you to remember", "Remember this.", "reply this 29 claude s1 resolved"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	// The agent owns the bundle's layout and fields.
	for _, unwanted := range []string{"<section>", "front matter", "status: draft", "tag"} {
		if strings.Contains(prompt, unwanted) {
			t.Errorf("prompt prescribes %q:\n%s", unwanted, prompt)
		}
	}
}
