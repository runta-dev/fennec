package board

import (
	"errors"
	"testing"
)

func waitingFormQuestion(t *testing.T) (Store, Project, Request, MainMessage) {
	t.Helper()
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Forms"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequest(project.ID, "person", "Choose", "Choose")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reconcile(project.ID, request.Number, request.Session, "live"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ask(project.ID, request.Number, request.Session); err != nil {
		t.Fatal(err)
	}
	question := Question{ID: "question-one", App: "claude-code", Kind: "question", Items: []QuestionItem{{Question: "Which region?", Options: []QuestionOption{{Label: "Singapore"}, {Label: "Tokyo"}}}}}
	request, err = store.SetQuestion(project.ID, request.Number, request.Session, question)
	if err != nil {
		t.Fatal(err)
	}
	message, err := store.PostForm(project.ID, "Choose a region", MessageForm{Kind: "form", Number: request.Number, Fields: []FormField{{ID: "region", Label: "Which region?", Kind: "single", Required: true, Options: []FormOption{{ID: "sg", Label: "Singapore"}, {ID: "jp", Label: "Tokyo"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return store, project, request, message
}

func TestFormAnswersExactWaitingQuestion(t *testing.T) {
	store, project, request, message := waitingFormQuestion(t)
	if message.Form.QuestionID != "question-one" {
		t.Fatal("question identity not captured")
	}
	out, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Values: map[string]FormValue{"region": {Picks: []string{"jp"}}}})
	if err != nil {
		t.Fatal(err)
	}
	request, err = store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if request.Answer == nil || request.Answer.Question != "question-one" || request.Answer.FormMessage != message.ID || len(request.Answer.Picks) != 1 || len(request.Answer.Picks[0]) != 1 || request.Answer.Picks[0][0] != 1 {
		t.Fatalf("wrong session answer: %+v", request.Answer)
	}
	count := len(request.Messages)
	if err := store.deliverFormResponse(project.ID, out); err != nil {
		t.Fatal(err)
	}
	after, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Messages) != count || after.Answer.UID != request.Answer.UID {
		t.Fatal("delivery retry duplicated answer")
	}
	if after.Messages[len(after.Messages)-1].FollowUp {
		t.Fatal("native answer was delivered as follow-up")
	}
}

func TestFormCannotAnswerReplacementQuestion(t *testing.T) {
	store, project, request, message := waitingFormQuestion(t)
	question := *request.Question
	question.ID = "question-two"
	if _, err := store.SetQuestion(project.ID, request.Number, request.Session, question); err != nil {
		t.Fatal(err)
	}
	_, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Values: map[string]FormValue{"region": {Picks: []string{"sg"}}}})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale submit: %v", err)
	}
	after, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if after.Answer != nil {
		t.Fatal("old form answered new question")
	}
	if err := store.retryFormResponses(project.ID); err != nil {
		t.Fatal(err)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if channel.Messages[0].Form.State != "closed" {
		t.Fatal("stale question left interactive controls")
	}
}

func TestFormCannotDeliverAfterQuestionReplacement(t *testing.T) {
	store, project, request, message := waitingFormQuestion(t)
	message.Form.Response = &FormResponse{By: "person", Values: map[string]FormValue{"region": {Picks: []string{"sg"}}}}
	question := *request.Question
	question.ID = "question-two"
	if _, err := store.SetQuestion(project.ID, request.Number, request.Session, question); err != nil {
		t.Fatal(err)
	}
	if err := store.deliverFormResponse(project.ID, message); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delivery: %v", err)
	}
	after, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if after.Answer != nil {
		t.Fatal("delayed form answered new question")
	}
}

func TestFormPreservesEachNativeTextAnswer(t *testing.T) {
	store, project, request, _ := waitingFormQuestion(t)
	question := Question{ID: "address", App: "claude-code", Kind: "question", Items: []QuestionItem{{Question: "Street"}, {Question: "City"}}}
	if _, err := store.SetQuestion(project.ID, request.Number, request.Session, question); err != nil {
		t.Fatal(err)
	}
	message, err := store.PostForm(project.ID, "Address", MessageForm{Kind: "form", Number: request.Number, Fields: []FormField{
		{ID: "street", Label: "Street", Kind: "text", Required: true},
		{ID: "city", Label: "City", Kind: "text", Required: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Values: map[string]FormValue{"street": {Text: "42 Example Road"}, "city": {Text: "Tokyo"}}}); err != nil {
		t.Fatal(err)
	}
	after, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if after.Answer == nil || after.Answer.Question != "address" || after.Answer.TextFor(0) != "42 Example Road" || after.Answer.TextFor(1) != "Tokyo" {
		t.Fatal("typed answers crossed question boundaries")
	}
}

func TestDecisionFormUsesNativePermissionAnswer(t *testing.T) {
	store, project, request, _ := waitingFormQuestion(t)
	question := Question{ID: "permission", App: "claude-code", Kind: "permission", Text: "approve Bash: make test"}
	if _, err := store.SetQuestion(project.ID, request.Number, request.Session, question); err != nil {
		t.Fatal(err)
	}
	message, err := store.PostForm(project.ID, "Run checks?", MessageForm{Kind: "decision", Number: request.Number})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Action: "approve"}); err != nil {
		t.Fatal(err)
	}
	after, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if after.Answer == nil || after.Answer.Question != "permission" || after.Answer.Allow == nil || !*after.Answer.Allow {
		t.Fatal("decision did not answer exact permission")
	}
}
