package linear

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A poll forwards every new comment written by someone else exactly once and
// never one the connected account wrote itself.
func TestPropertyPollSuppressesOwnCommentEchoes(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		options := PollOptions{Home: home, Project: "project", Monitor: "linear", Team: testTeam, State: filepath.Join(home, "state.json")}
		var created time.Time
		var comments []comment
		own := map[string]bool{}
		for i := range 1 + r.Intn(6) {
			author := proptest.Pick(r, "person", "person", "reporter", "user-"+proptest.Word(r, 6))
			body := fmt.Sprintf("body-%d-%s", i, proptest.Word(r, 10))
			id := fmt.Sprintf("comment-%d", i)
			own[id] = author == "person"
			comments = append(comments, comment{ID: id, Body: body, User: person{ID: author, Name: author}, Issue: issue{ID: testIssue, Title: "Fennec feedback"}})
		}
		client := testClient(t, func(request apiRequest) any {
			switch {
			case strings.Contains(request.Query, "viewer"):
				return identityData()
			case strings.Contains(request.Query, "team(id:"):
				return map[string]any{"data": map[string]any{"team": map[string]string{"id": testTeam}}}
			case strings.Contains(request.Query, "attachments(first:"):
				return map[string]any{"data": map[string]any{"issue": map[string]any{"attachments": map[string]any{"nodes": []any{}}}}}
			case strings.Contains(request.Query, "issues(first:"):
				return pageData("issues", []issue{}, "")
			case strings.Contains(request.Query, "comments(first:"):
				out := make([]comment, len(comments))
				for i, c := range comments {
					c.CreatedAt = created
					out[i] = c
				}
				return pageData("comments", out, "")
			default:
				t.Errorf("unexpected query: %s", request.Query)
				return nil
			}
		})
		var output bytes.Buffer
		if err := client.Poll(context.Background(), options, &output); err != nil {
			t.Fatal(err)
		}
		output.Reset()
		created = time.Now().UTC()
		if err := client.Poll(context.Background(), options, &output); err != nil {
			t.Fatal(err)
		}
		for id, mine := range own {
			if n := strings.Count(output.String(), `"linear:comment:`+id+`"`); mine && n != 0 || !mine && n != 1 {
				t.Fatalf("%s (own=%v) forwarded %d times: %s", id, mine, n, output.String())
			}
		}
	})
}
