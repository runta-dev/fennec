package github

import (
	"context"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls [][]string
}

func (f *fakeRunner) Run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	endpoint := args[len(args)-1]
	if strings.HasSuffix(endpoint, "/comments?per_page=100") || strings.HasSuffix(endpoint, "/reviews?per_page=100") {
		return []byte(`[]`), nil
	}
	if endpoint == "user" {
		return []byte(`{"login":"test-user"}`), nil
	}
	if strings.Contains(endpoint, "/issues?state=") {
		return []byte(`[{"number":13,"title":"Pull","pull_request":{}},{"number":12,"title":"Issue"}]`), nil
	}
	return []byte(`{"number":12,"title":"Read directly"}`), nil
}

func TestScopedGitHubReads(t *testing.T) {
	runner := &fakeRunner{}
	client := Client{Runner: runner}
	if _, err := client.Read(context.Background(), "owner/repo", 12, true); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 3 || runner.calls[0][0] != "api" || runner.calls[0][1] != "repos/owner/repo/pulls/12" {
		t.Fatalf("calls: %+v", runner.calls)
	}
	if _, err := client.Read(context.Background(), "not-a-repository", 12, false); err == nil {
		t.Fatal("expected repository validation")
	}
	listed, err := client.List(context.Background(), "owner/repo", "", 1, false)
	if err != nil || len(listed.(map[string]any)["items"].([]map[string]any)) != 1 {
		t.Fatalf("list: %+v, %v", listed, err)
	}
	status, err := client.Status(context.Background())
	if err != nil || status.(map[string]any)["login"] != "test-user" {
		t.Fatalf("status: %+v, %v", status, err)
	}
}
