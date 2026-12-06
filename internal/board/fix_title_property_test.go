package board

import (
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"

	"fennec/internal/proptest"
)

// Any single new failure, whatever its length or script, files a fix request.
func TestPropertyFixFireTitleAlwaysValid(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store, project := watcherProject(t)
		doneFirst(t, store, project.ID)
		watcher := ciFix()
		watcher.Fix.Known = nil
		watcher.Fix.Title = strings.TrimSpace(proptest.Printable(r, 60))
		if watcher.Fix.Title == "" {
			watcher.Fix.Title = "Fix CI"
		}
		if _, err := store.ProposeWatcher(project.ID, ProposeCreate, watcher, "Inspect hourly.", 0); err != nil {
			t.Fatal(err)
		}
		failure := proptest.Pick(r, "x", proptest.Multibyte(r)) + strings.TrimSpace(proptest.Printable(r, 400))
		failure += strings.Repeat(proptest.Pick(r, "a", proptest.Multibyte(r)), r.Intn(300))
		result, err := store.FileFixFire(project.ID, watcher.Name, failure+"\n1\n", FixFire{Summary: "Hourly inspection", Detail: failure})
		if err != nil || result.Filed == 0 {
			t.Fatalf("file fix for %d-rune failure: %+v %v", utf8.RuneCountInString(failure), result, err)
		}
	})
}
