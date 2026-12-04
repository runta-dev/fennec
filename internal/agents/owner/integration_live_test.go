package owner

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"fennec/internal/integration"
)

func TestConnectedIntegrationToolsLive(t *testing.T) {
	if os.Getenv("FENNEC_INTEGRATION_LIVE") != "1" {
		t.Skip("live Integration acceptance is opt-in")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	tools := Tools{IntegrationCall: func(ctx context.Context, project, service, action string, params map[string]any) (any, error) {
		return integration.CallForProject(ctx, home, project, service, action, params)
	}}
	call := func(service, action, input string) string {
		t.Helper()
		result, err := tools.Call("integration", json.RawMessage(input))
		if err != nil {
			t.Fatalf("%s %s: %v", service, action, err)
		}
		return result
	}

	conversation := os.Getenv("FENNEC_LIVE_DISCORD_CONVERSATION")
	if conversation == "" {
		t.Fatal("FENNEC_LIVE_DISCORD_CONVERSATION is required")
	}
	discordResult := call("discord", "read", `{"service":"discord","action":"read","conversation":`+strconv.Quote(conversation)+`,"limit":10}`)
	var discordRead struct {
		Messages []struct {
			ID        string `json:"id"`
			Timestamp string `json:"timestamp"`
			Content   string `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal([]byte(discordResult), &discordRead) != nil || len(discordRead.Messages) == 0 {
		t.Fatalf("Discord returned no readable message: %s", discordResult)
	}
	latest := discordRead.Messages[len(discordRead.Messages)-1]
	t.Logf("Discord owner read: id=%s timestamp=%s content=%q", latest.ID, latest.Timestamp, latest.Content)

	linearResult := call("linear", "search", `{"service":"linear","action":"search","limit":1}`)
	var linearIssues []struct {
		ID         string `json:"id"`
		Identifier string `json:"identifier"`
	}
	if json.Unmarshal([]byte(linearResult), &linearIssues) != nil || len(linearIssues) == 0 {
		t.Fatalf("Linear returned no issue: %s", linearResult)
	}
	linearRead := call("linear", "read", `{"service":"linear","action":"read","issue":`+strconv.Quote(linearIssues[0].ID)+`}`)
	t.Logf("Linear owner read: identifier=%s", linearIssues[0].Identifier)
	var linearIssue struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(linearRead), &linearIssue) != nil || linearIssue.ID != linearIssues[0].ID {
		t.Fatalf("Linear read mismatch: %s", linearRead)
	}

	notionResult := call("notion", "search", `{"service":"notion","action":"search"}`)
	var notionSearch struct {
		Pages []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"pages"`
	}
	if json.Unmarshal([]byte(notionResult), &notionSearch) != nil || len(notionSearch.Pages) == 0 {
		t.Fatalf("Notion returned no page: %s", notionResult)
	}
	notionRead := call("notion", "read", `{"service":"notion","action":"read","page_id":`+strconv.Quote(notionSearch.Pages[0].ID)+`}`)
	var notionPage struct {
		Page struct {
			ID string `json:"id"`
		} `json:"page"`
	}
	if json.Unmarshal([]byte(notionRead), &notionPage) != nil || notionPage.Page.ID == "" {
		t.Fatalf("Notion read failed: %s", notionRead)
	}
	t.Logf("Notion owner read: page_id=%s title=%q", notionPage.Page.ID, notionSearch.Pages[0].Title)

	repo := os.Getenv("FENNEC_LIVE_GITHUB_REPO")
	if repo == "" {
		repo = "runta-dev/fennec"
	}
	githubResult := call("github", "search", `{"service":"github","action":"search","repo":`+strconv.Quote(repo)+`,"limit":1}`)
	var githubList struct {
		Items []struct {
			Number int `json:"number"`
		} `json:"items"`
	}
	if json.Unmarshal([]byte(githubResult), &githubList) != nil || len(githubList.Items) == 0 {
		t.Fatalf("GitHub returned no issue: %s", githubResult)
	}
	githubRead := call("github", "read", `{"service":"github","action":"read","repo":`+strconv.Quote(repo)+`,"number":`+strconv.Itoa(githubList.Items[0].Number)+`}`)
	var githubItem struct {
		Item struct {
			Number int `json:"number"`
		} `json:"item"`
	}
	if json.Unmarshal([]byte(githubRead), &githubItem) != nil || githubItem.Item.Number != githubList.Items[0].Number {
		t.Fatalf("GitHub read mismatch: %s", githubRead)
	}
	t.Logf("GitHub owner read: repo=%s issue=%d", repo, githubItem.Item.Number)
}
