package board

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// FEN-857: the run prompt points at `queue help form` instead of carrying the
// form format, and states the background-wait rules once; no rule is lost.
func TestRunPromptKeepsRulesWithoutRepeatingThem(t *testing.T) {
	p := Project{ID: "this", Key: "THI", Name: "Fennec"}
	r := Request{Number: 29, Title: "Short", Status: Working, Agent: "agy", Session: "s1",
		Messages: []Message{{ID: 1, Author: "shiqi", Body: "Do it."}}}
	command := "fennec-terminal queue"
	prompt := RunPrompt(p, r, command)
	for _, want := range []string{
		command + " form this 29 agy s1",
		"`" + command + " help form`",
		"relay a native waiting question",
		"request credentials or payment data",
		"A final answer in the agent terminal does not post to this thread",
		"agent-native background completion notification or accepted scheduled wakeup",
		"external systemd/nohup monitor is not one",
		"Do not rely on the request becoming stalled",
		"saying you will continue later keeps nothing running",
		command + " progress this 29 agy s1",
		command + " reply this 29 agy s1 resolved",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	for _, moved := range []string{"Field kinds", "question_id", "stepwise", "background-wait exception"} {
		if strings.Contains(prompt, moved) {
			t.Errorf("prompt still carries %q:\n%s", moved, prompt)
		}
	}
	// The run's full command is spelled out once per verb, not repeated.
	if n := strings.Count(prompt, command+" form "); n != 1 {
		t.Errorf("form command appears %d times", n)
	}
	if n := strings.Count(prompt, command+" reply "); n != 1 {
		t.Errorf("reply command appears %d times", n)
	}
}

func TestQueueHelpFormCarriesTheFormatRules(t *testing.T) {
	var out bytes.Buffer
	if err := AgentCommand(t.TempDir(), []string{"help", "form"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"kind decision", "task for an action", "single, multi, text", "{id,label}", "other permits", "stepwise", "question_id", "Password entry is unavailable", "never request credentials or payment data"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help form lacks %q:\n%s", want, out.String())
		}
	}
}

func TestQueueFormReturnsTheFormatWhenStdinIsNotAForm(t *testing.T) {
	err := AgentCommand(t.TempDir(), []string{"form", "this", "1", "claude", "s1"}, strings.NewReader("not json"), &bytes.Buffer{})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Field kinds") {
		t.Fatalf("err = %v", err)
	}
}
