package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func requestIndexStore(t *testing.T, count int) Store {
	t.Helper()
	store := testStore(t)
	if _, err := store.CreateProject(Project{Name: "Fennec"}); err != nil {
		t.Fatal(err)
	}
	for index := range count {
		request, err := store.CreateRequest("fennec", "person", fmt.Sprintf("Request %d", index), strings.Repeat("Long request body. ", 1000))
		if err != nil {
			t.Fatal(err)
		}
		request.Messages[0].Attachments = []Attachment{{Thumbnail: strings.Repeat("image", 10000)}}
		if err := store.commit(store.requestPath("fennec", request.Number), request); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-5 * time.Second)
		if err := os.Chtimes(store.requestPath("fennec", request.Number), old, old); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func TestRequestIndexPagesAreSmallAndComplete(t *testing.T) {
	store := requestIndexStore(t, 63)
	first, err := store.RequestIndex("fennec", 0, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(first)
	if len(encoded) > 24<<10 || strings.Contains(string(encoded), "imageimage") || strings.Contains(string(encoded), "input_uids") {
		t.Fatalf("unexpected first page: %d bytes", len(encoded))
	}
	if len(first.Items) != RequestPageSize || first.Total != 63 {
		t.Fatal(first)
	}
	seen := map[int]bool{}
	for page := first; ; {
		for _, item := range page.Items {
			if len(item.Runs) != 1 || item.Runs[0].Session == "" {
				t.Fatal("session lookup reference missing")
			}
			if seen[item.Number] {
				t.Fatalf("duplicate %d", item.Number)
			}
			seen[item.Number] = true
		}
		if page.Next == 0 {
			break
		}
		page, err = store.RequestIndex("fennec", page.Next, first.Revision, 0)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 63 {
		t.Fatal(len(seen))
	}
	request, err := store.Request("fennec", 1)
	if err != nil || len(request.Messages[0].Body) < 1000 || request.Messages[0].Attachments[0].Thumbnail == "" {
		t.Fatal("detail lost its content", err)
	}
}

// FEN-693: running requests rewrite their Updated with every bit of output.
// That must neither move them in the list nor invalidate a paged read that
// is under way, or a client reading many pages starts over forever.
func TestRequestIndexRunningOutputKeepsOrderAndRevision(t *testing.T) {
	store := requestIndexStore(t, 25)
	for _, number := range []int{3, 4, 5} {
		request, _ := store.Request("fennec", number)
		request.Status = Working
		request.Created = time.Now().Add(time.Duration(number) * time.Hour)
		if err := store.commit(store.requestPath("fennec", number), request); err != nil {
			t.Fatal(err)
		}
	}
	running := func(page RequestPage) []int {
		var numbers []int
		for _, item := range page.Items {
			if item.Number >= 3 && item.Number <= 5 {
				numbers = append(numbers, item.Number)
			}
		}
		return numbers
	}
	first, err := store.RequestIndex("fennec", 0, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(running(first)); got != "[5 4 3]" {
		t.Fatalf("running newest filed first, got %s", got)
	}
	// The oldest running request reports output.
	request, _ := store.Request("fennec", 3)
	request.Updated = time.Now().Add(time.Minute)
	if err := store.commit(store.requestPath("fennec", 3), request); err != nil {
		t.Fatal(err)
	}
	again, err := store.RequestIndex("fennec", 0, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(running(again)); got != "[5 4 3]" {
		t.Fatalf("output moved a running request: %s", got)
	}
	if again.Revision != first.Revision {
		t.Fatal("output changed the paging revision")
	}
	if _, err := store.RequestIndex("fennec", first.Next, first.Revision, 0); err != nil {
		t.Fatal("a paged read failed over output:", err)
	}
}

func TestRequestIndexChangesDeletionAndPaginationConflict(t *testing.T) {
	store := requestIndexStore(t, 25)
	first, err := store.RequestIndex("fennec", 0, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := store.RequestIndex("fennec", 0, "", first.At)
	if err != nil || len(unchanged.Items) != 0 || len(unchanged.IDs) != 25 {
		t.Fatal(unchanged, err)
	}
	changedRequest, _ := store.Request("fennec", 1)
	changedRequest.Status = NeedsYou
	if err := store.commit(store.requestPath("fennec", 1), changedRequest); err != nil {
		t.Fatal(err)
	}
	deleted, _ := store.Request("fennec", 2)
	deleted.Deleted = true
	if err := store.commit(store.requestPath("fennec", 2), deleted); err != nil {
		t.Fatal(err)
	}
	changed, err := store.RequestIndex("fennec", 0, "", first.At)
	if err != nil || len(changed.Items) != 1 || changed.Items[0].Number != 1 || changed.Items[0].Status != NeedsYou || len(changed.IDs) != 24 {
		t.Fatal(changed, err)
	}
	for _, number := range changed.IDs {
		if number == 2 {
			t.Fatal("deleted request retained")
		}
	}
	if _, err := store.RequestIndex("fennec", first.Next, first.Revision, 0); !errors.Is(err, ErrConflict) {
		t.Fatal("mixed snapshots accepted", err)
	}
	reset, err := store.RequestIndex("fennec", 0, "", 1)
	if err != nil || !reset.Reset || len(reset.Items) != RequestPageSize || reset.Next == 0 {
		t.Fatal(reset, err)
	}
}

func TestRequestIndexRoutes(t *testing.T) {
	store := requestIndexStore(t, 1)
	for path, status := range map[string]int{
		"/requests/index":               200,
		"/requests/index/nope/revision": 400,
		"/requests/index/0/old":         409,
		"/requests/changes/0":           400,
		"/requests/changes/bad":         400,
		"/requests/1":                   200,
	} {
		response := httptest.NewRecorder()
		store.Handler().ServeHTTP(response, httptest.NewRequest("GET", "http://board.fennec/v1/projects/fennec"+path, nil))
		if response.Code != status {
			t.Fatalf("%s: %d: %s", path, response.Code, response.Body.String())
		}
	}
}
