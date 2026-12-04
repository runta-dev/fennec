package board

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFixFireLongFailurePreservesDetail(t *testing.T) {
	for _, failure := range []string{strings.Repeat("Inspect the dedicated test account. ", 70), strings.Repeat("巡检", 150)} {
		t.Run(failure[:6], func(t *testing.T) {
			store, project := watcherProject(t)
			doneFirst(t, store, project.ID)
			watcher := ciFix()
			watcher.Fix.Known = nil
			if _, err := store.ProposeWatcher(project.ID, ProposeCreate, watcher, "Inspect hourly.", 0); err != nil {
				t.Fatal(err)
			}
			result, err := store.FileFixFire(project.ID, watcher.Name, failure+"\n1\n", FixFire{Summary: "Hourly inspection", Detail: failure})
			if err != nil || result.Filed == 0 {
				t.Fatalf("file fix: %+v %v", result, err)
			}
			request, err := store.Request(project.ID, result.Filed)
			if err != nil {
				t.Fatal(err)
			}
			if utf8.RuneCountInString(request.Title) != maxTitle || !strings.HasSuffix(request.Title, "…") {
				t.Fatalf("title: %q", request.Title)
			}
			if !strings.Contains(request.Messages[0].Body, strings.TrimSpace(failure)) {
				t.Fatal("full detail missing from request body")
			}
		})
	}
}

func TestCreateRequestExplainsTitleLimit(t *testing.T) {
	store, project := watcherProject(t)
	_, err := store.CreateRequest(project.ID, "jordan", strings.Repeat("x", maxTitle)+"…", "Inspect.")
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "request title is 201 characters; maximum is 200") {
		t.Fatalf("title validation: %v", err)
	}
}
