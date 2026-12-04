package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fennec/internal/formvault"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestFormSubmissionValidation(t *testing.T) {
	form := MessageForm{Kind: "form", Fields: []FormField{
		{ID: "choice", Label: "Choose", Kind: "single", Required: true, Other: true, Options: []FormOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}},
		{ID: "email", Label: "Email", Kind: "text", Required: true, Format: "email"},
	}}
	valid := FormSubmission{Author: "person", Values: map[string]FormValue{"choice": {Picks: []string{"a"}}, "email": {Text: "a@example.com"}}}
	if _, err := validateFormSubmission(form, valid); err != nil {
		t.Fatal(err)
	}
	for _, value := range []FormValue{{Picks: []string{"missing"}}, {Picks: []string{"a", "b"}}, {Picks: []string{"a", "a"}}, {Picks: []string{"a"}, Other: "custom"}, {SecretRef: "secret:forged"}, {}} {
		valid.Values["choice"] = value
		if _, err := validateFormSubmission(form, valid); err == nil {
			t.Fatalf("accepted invalid choice: %+v", value)
		}
	}
	valid.Values["choice"] = FormValue{Other: "custom"}
	if _, err := validateFormSubmission(form, valid); err != nil {
		t.Fatal(err)
	}
	valid.Values["email"] = FormValue{Text: "Person <a@example.com>"}
	if _, err := validateFormSubmission(form, valid); err == nil {
		t.Fatal("accepted display name")
	}
}

func TestFormSecretsNeverEnterChannelOrWake(t *testing.T) {
	store := testStore(t)
	store.FormSecrets = testFormSecretSink{}
	project, err := store.CreateProject(Project{Name: "Forms"})
	if err != nil {
		t.Fatal(err)
	}
	message, err := store.PostForm(project.ID, "Connect account", MessageForm{Kind: "form", Fields: []FormField{{ID: "token", Label: "Token", Kind: "password", Required: true}}})
	if err != nil {
		t.Fatal(err)
	}
	secret := "sensitive-value-for-regression"
	if _, err = store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Values: map[string]FormValue{"token": {Text: secret}}}); err == nil {
		t.Fatal("accepted plaintext through normal answer")
	}
	out, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Secrets: map[string]string{"token": sealedTestSecret(t, secret)}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.Form.Response.Values["token"].SecretRef, "secret:") {
		t.Fatal("missing reference")
	}
	encoded, _ := json.Marshal(out)
	if strings.Contains(string(encoded), secret) {
		t.Fatal("response leaked secret")
	}
	err = filepath.WalkDir(store.Home, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), secret) {
			t.Errorf("plaintext in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := channel.Messages[len(channel.Messages)-1]
	if last.Wake == nil || last.Wake.Kind != "form-response" || !strings.Contains(last.Body, "secret:") {
		t.Fatalf("missing structured wake: %+v", last)
	}
}

type testFormSecretSink struct{}

func sealedTestSecret(t *testing.T, secret string) string {
	t.Helper()
	public, _ := formvault.PublicKey(bytes.Repeat([]byte{1}, 32))
	sealed, err := formvault.Seal(public, formvault.Grant{Secret: []byte(secret), Target: formvault.Target{URL: "https://example.com/connect", Method: "POST", Header: "Authorization"}})
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func (testFormSecretSink) StoreFormSecret(project string, message int, field, reference string, plaintext []byte) error {
	return nil
}

type failingFormSecretSink struct {
	buffer []byte
}

func (sink *failingFormSecretSink) StoreFormSecret(project string, message int, field, reference string, plaintext []byte) error {
	sink.buffer = plaintext
	return errors.New(string(plaintext))
}

func TestFormSecretFailureDoesNotExposeProviderErrorOrSubmit(t *testing.T) {
	store := testStore(t)
	sink := &failingFormSecretSink{}
	store.FormSecrets = sink
	project, err := store.CreateProject(Project{Name: "Forms"})
	if err != nil {
		t.Fatal(err)
	}
	message, err := store.PostForm(project.ID, "Connect account", MessageForm{Kind: "form", Fields: []FormField{{ID: "token", Label: "Token", Kind: "password", Required: true}}})
	if err != nil {
		t.Fatal(err)
	}
	secret := "provider-error-secret-fixture"
	_, err = store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Secrets: map[string]string{"token": sealedTestSecret(t, secret)}})
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("provider failure was ignored or exposed")
	}
	for _, value := range sink.buffer {
		if value != 0 {
			t.Fatal("temporary provider buffer was not cleared")
		}
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if channel.Messages[0].Form.State != "pending" || channel.Messages[0].Form.Response != nil || len(channel.MainPending()) != 0 {
		t.Fatal("failed storage submitted an answer or woke the owner")
	}
	store.FormSecrets = testFormSecretSink{}
	if _, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Secrets: map[string]string{"token": sealedTestSecret(t, secret)}}); err != nil {
		t.Fatalf("retry after storage recovered: %v", err)
	}
}

func TestPasswordFormsFailClosedWithoutSecureStorage(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Forms"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.PostForm(project.ID, "Enter token", MessageForm{Kind: "form", Fields: []FormField{{ID: "token", Label: "Token", Kind: "password"}}})
	if err == nil {
		t.Fatal("created a password form without secure storage")
	}
}

func TestThreadFormResponseIsDeliveredOnce(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Which region?")
	message, err := store.PostForm(project.ID, "Which region?", MessageForm{Kind: "form", Number: request.Number, Fields: []FormField{{ID: "region", Label: "Region", Kind: "text", Required: true}}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Values: map[string]FormValue{"region": {Text: "Singapore"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.deliverFormResponse(project.ID, out); err != nil {
		t.Fatal(err)
	}
	request, err = store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, message := range request.Messages {
		if strings.HasPrefix(message.Body, "Form response:") {
			count++
			if !strings.Contains(message.Body, `"region":{"text":"Singapore"}`) {
				t.Fatal("not structured")
			}
			var response struct {
				FormResponse
				Fields []FormField `json:"fields"`
			}
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(message.Body, "Form response:"))), &response); err != nil {
				t.Fatal(err)
			}
			if len(response.Fields) != 1 || response.Fields[0].Label != "Region" || response.Values["region"].Text != "Singapore" {
				t.Fatal("thread response must preserve field metadata and the original answers")
			}
		}
	}
	if count != 1 {
		t.Fatalf("delivered %d times", count)
	}
}

func TestFormSubmissionExactlyOnce(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Forms"})
	if err != nil {
		t.Fatal(err)
	}
	message, err := store.PostForm(project.ID, "Sign in: https://example.com/login", MessageForm{Kind: "task"})
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		group.Go(func() {
			_, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Action: "cannot"})
			results <- err
		})
	}
	group.Wait()
	close(results)
	success, decided := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrDecided) {
			decided++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || decided != 1 {
		t.Fatalf("success=%d decided=%d", success, decided)
	}
	channel, _ := store.Main(project.ID)
	body := channel.Messages[len(channel.Messages)-1].Body
	for _, guidance := range []string{"First check whether the requested step is necessary", "already satisfied", "existing authorized setup", "does not establish a failed attempt", "ask only for the remaining"} {
		if !strings.Contains(body, guidance) {
			t.Fatalf("missing owner reassessment guidance: %s", guidance)
		}
	}
}

func TestFormDeliveryRecoveryDoesNotDuplicateThreadReply(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Finish signing in")
	message, err := store.PostForm(project.ID, "Finish signing in: https://example.com/login", MessageForm{Kind: "task", Number: request.Number})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Action: "done"}); err != nil {
		t.Fatal(err)
	}
	_, err = store.changeMain(project.ID, func(channel *MainChannel) error {
		channel.Messages[0].Form.Delivered = false
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.retryFormResponses(project.ID); err != nil {
		t.Fatal(err)
	}
	request, err = store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, response := range request.Messages {
		if strings.HasPrefix(response.Body, "Form response:") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("recovery delivered %d replies", count)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !channel.Messages[0].Form.Delivered || len(channel.MainPending()) != 1 {
		t.Fatal("recovery did not settle delivery with exactly one owner wake")
	}
}

func TestFormRejectsAnswerFromReplacedSession(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Finish signing in")
	message, err := store.PostForm(project.ID, "Finish signing in: https://example.com/login", MessageForm{Kind: "task", Number: request.Number})
	if err != nil {
		t.Fatal(err)
	}
	request.Session = "replacement-session"
	if err := store.commit(store.requestPath(project.ID, request.Number), request); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Action: "done"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("late answer: %v", err)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if channel.Messages[0].Form.Response != nil || len(channel.MainPending()) != 0 {
		t.Fatal("rejected answer was persisted or woke the owner")
	}
}

func TestFormCannotReopenResolvedThread(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Sign in")
	message, err := store.PostForm(project.ID, "Sign in: https://example.com/login", MessageForm{Kind: "task", Number: request.Number})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Change(project.ID, request.Number, Resolved); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Action: "done"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("resolved thread accepted answer: %v", err)
	}
	if _, err := store.PostForm(project.ID, "Sign in: https://example.com/login", MessageForm{Kind: "task", Number: request.Number}); !errors.Is(err, ErrConflict) {
		t.Fatal("created form for resolved thread")
	}
}
