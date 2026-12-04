package board

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMobilePagedRequestsFirstScreenAndDonePagination(t *testing.T) {
	store := testStore(t)
	if _, err := store.CreateProject(Project{Name: "Fennec"}); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// Create 3 active threads (working, you, review) and 25 resolved threads.
	activeStatuses := []string{Working, NeedsYou, Review}
	for i, status := range activeStatuses {
		req, err := store.CreateRequest("fennec", "person", fmt.Sprintf("Active %d", i+1), "body")
		if err != nil {
			t.Fatal(err)
		}
		req.Status = status
		req.Updated = base.Add(time.Duration(i+1) * time.Minute)
		req.Runs = []Run{{ID: "r1", Session: "s1", InputUIDs: []string{"u1", "u2"}, InputAfter: 5}}
		if err := store.commit(store.requestPath("fennec", req.Number), req); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 25; i++ {
		req, err := store.CreateRequest("fennec", "person", fmt.Sprintf("Done %d", i), "body")
		if err != nil {
			t.Fatal(err)
		}
		req.Status = Resolved
		req.Updated = base.Add(time.Duration(100+i) * time.Minute)
		req.Runs = []Run{{ID: "r1", Session: "s1", InputUIDs: []string{"u1"}, InputAfter: 2}}
		if err := store.commit(store.requestPath("fennec", req.Number), req); err != nil {
			t.Fatal(err)
		}
	}

	handler := store.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://board.fennec"+path, nil))
		return w
	}

	// 1. Legacy endpoint without paged=1 still returns full JSON array for old clients & Desktop.
	legacyResp := get("/v1/projects/fennec/requests?view=mobile")
	if legacyResp.Code != http.StatusOK {
		t.Fatalf("legacy status %d: %s", legacyResp.Code, legacyResp.Body.String())
	}
	var legacy []Summary
	if err := json.Unmarshal(legacyResp.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("legacy decode: %v", err)
	}
	if len(legacy) != 28 {
		t.Fatalf("legacy len = %d, want 28", len(legacy))
	}

	// 2. First screen: paged=1&done_limit=10 returns all 3 active + 10 newest resolved.
	firstResp := get("/v1/projects/fennec/requests?view=mobile&paged=1&done_limit=10")
	if firstResp.Code != http.StatusOK {
		t.Fatalf("first page status %d: %s", firstResp.Code, firstResp.Body.String())
	}
	var first RequestMobilePage
	if err := json.Unmarshal(firstResp.Body.Bytes(), &first); err != nil {
		t.Fatalf("first page decode: %v", err)
	}
	if len(first.Items) != 13 {
		t.Fatalf("first page items = %d, want 13 (3 active + 10 done)", len(first.Items))
	}
	if first.DoneTotal != 25 || first.DoneNext != 10 || !first.HasMoreDone {
		t.Fatalf("unexpected paging metadata: %+v", first)
	}
	// Verify view=mobile stripped input_uids.
	for _, item := range first.Items {
		for _, run := range item.Runs {
			if len(run.InputUIDs) != 0 || run.InputAfter != 0 {
				t.Fatalf("view=mobile did not strip run inputs on #%d", item.Number)
			}
		}
	}
	// Verify newest resolved items came first (numbers 28 down to 19).
	seenDone := map[int]bool{}
	var doneOrder []int
	for _, item := range first.Items {
		if item.Status == Resolved {
			seenDone[item.Number] = true
			doneOrder = append(doneOrder, item.Number)
		}
	}
	if len(doneOrder) != 10 || doneOrder[0] != 28 || doneOrder[9] != 19 {
		t.Fatalf("unexpected first done order: %v", doneOrder)
	}

	// 3. Paginate remaining resolved threads with status=resolved&offset=...&limit=10.
	offset := first.DoneNext
	for offset > 0 {
		resp := get(fmt.Sprintf("/v1/projects/fennec/requests?view=mobile&paged=1&status=resolved&offset=%d&limit=10", offset))
		if resp.Code != http.StatusOK {
			t.Fatalf("done page offset %d status %d: %s", offset, resp.Code, resp.Body.String())
		}
		var page RequestMobilePage
		if err := json.Unmarshal(resp.Body.Bytes(), &page); err != nil {
			t.Fatalf("done page decode: %v", err)
		}
		if page.DoneTotal != 25 {
			t.Fatalf("done_total = %d, want 25", page.DoneTotal)
		}
		for _, item := range page.Items {
			if item.Status != Resolved {
				t.Fatalf("non-resolved item in done page: #%d (%s)", item.Number, item.Status)
			}
			if seenDone[item.Number] {
				t.Fatalf("duplicate done item #%d", item.Number)
			}
			seenDone[item.Number] = true
			doneOrder = append(doneOrder, item.Number)
		}
		if page.HasMoreDone {
			offset = page.DoneNext
		} else {
			offset = 0
		}
	}
	if len(seenDone) != 25 {
		t.Fatalf("paginated done count = %d, want 25", len(seenDone))
	}
	for i := 1; i < len(doneOrder); i++ {
		if doneOrder[i-1] <= doneOrder[i] {
			t.Fatalf("done items not strictly descending: %v", doneOrder)
		}
	}

	// 4. Invalid query parameters return 400.
	for _, bad := range []string{
		"/v1/projects/fennec/requests?paged=1&done_limit=-1",
		"/v1/projects/fennec/requests?paged=1&done_limit=abc",
		"/v1/projects/fennec/requests?paged=1&status=resolved&offset=-5",
		"/v1/projects/fennec/requests?paged=1&status=resolved&limit=0",
		"/v1/projects/fennec/requests?paged=1&status=bogus",
	} {
		if resp := get(bad); resp.Code != http.StatusBadRequest {
			t.Fatalf("%s returned %d, want 400", bad, resp.Code)
		}
	}
}
