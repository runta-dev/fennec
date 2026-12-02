package board

import (
	"encoding/json"
	"errors"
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
	out, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Secrets: map[string]string{"token": secret}})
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

func TestFormSubmissionExactlyOnce(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Forms"})
	if err != nil {
		t.Fatal(err)
	}
	message, err := store.PostForm(project.ID, "Sign in", MessageForm{Kind: "task"})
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
	if !strings.Contains(channel.Messages[len(channel.Messages)-1].Body, "Ask what is blocking") {
		t.Fatal("missing owner follow-up")
	}
}
