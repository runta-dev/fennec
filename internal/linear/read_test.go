package linear

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIssueReadAndSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Query string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(request.Query, "issue(id:") {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"issue": map[string]any{
				"id": "issue-id", "identifier": "FEN-1", "title": "Read me", "url": "https://linear.app/FEN-1",
				"comments": map[string]any{"nodes": []map[string]any{{"id": "comment-id", "body": "Comment"}}},
			}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"issues": map[string]any{
			"nodes": []map[string]any{{"id": "issue-id", "identifier": "FEN-1", "title": "Read me"}},
		}}})
	}))
	defer server.Close()
	client := &Client{key: "lin_api_test", endpoint: server.URL, http: server.Client()}
	issue, err := client.Issue(context.Background(), "FEN-1")
	if err != nil || issue.Identifier != "FEN-1" || issue.Comments == nil || len(issue.Comments.Nodes) != 1 {
		t.Fatalf("issue: %+v, %v", issue, err)
	}
	issues, err := client.Issues(context.Background(), "Read", 1)
	if err != nil || len(issues) != 1 || issues[0].Title != "Read me" {
		t.Fatalf("issues: %+v, %v", issues, err)
	}
}
