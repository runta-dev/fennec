package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

const testTeam = "11111111-1111-4111-8111-111111111111"
const testIssue = "22222222-2222-4222-8222-222222222222"

type apiRequest struct {
	Query     string                     `json:"query"`
	Variables map[string]json.RawMessage `json:"variables"`
}

func testClient(t *testing.T, handler func(apiRequest) any) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "lin_api_test" {
			t.Error("missing authorization")
		}
		var input apiRequest
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
			t.Error(err)
			writer.WriteHeader(400)
			return
		}
		json.NewEncoder(writer).Encode(handler(input))
	}))
	t.Cleanup(server.Close)
	return &Client{key: "lin_api_test", endpoint: server.URL, http: server.Client()}
}

func identityData() any {
	return map[string]any{"data": map[string]any{"viewer": map[string]any{"id": "person", "name": "Person", "organization": map[string]string{"id": "workspace", "name": "Workspace"}}}}
}
func pageData(field string, nodes any, next string) any {
	return map[string]any{"data": map[string]any{field: map[string]any{"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": next != "", "endCursor": next}}}}
}

func TestPollBaselinePaginationAndDedup(t *testing.T) {
	home := t.TempDir()
	options := PollOptions{Home: home, Project: "project", Monitor: "linear", Team: testTeam, TitleContains: "Fennec", State: filepath.Join(home, "state.json")}
	var created time.Time
	issueCalls := 0
	client := testClient(t, func(request apiRequest) any {
		switch {
		case strings.Contains(request.Query, "viewer"):
			return identityData()
		case strings.Contains(request.Query, "team(id:"):
			return map[string]any{"data": map[string]any{"team": map[string]string{"id": testTeam}}}
		case strings.Contains(request.Query, "attachments(first:"):
			return map[string]any{"data": map[string]any{"issue": map[string]any{"attachments": map[string]any{"nodes": []any{}}}}}
		case strings.Contains(request.Query, "issues(first:"):
			issueCalls++
			filter := string(request.Variables["filter"])
			if !strings.Contains(filter, testTeam) || !strings.Contains(filter, "Fennec") || !strings.Contains(filter, "createdAt") {
				t.Errorf("missing scope: %s", filter)
			}
			if string(request.Variables["after"]) == "null" {
				return pageData("issues", []issue{{ID: testIssue, Title: "Fennec feedback", Description: "original body", CreatedAt: created, Creator: person{Name: "Reporter"}, URL: "https://linear.app/test/issue/RT-1"}}, "second")
			}
			return pageData("issues", []issue{}, "")
		case strings.Contains(request.Query, "comments(first:"):
			return pageData("comments", []comment{
				{ID: "comment", Body: "new comment", User: person{ID: "reporter"}, CreatedAt: created, Issue: issue{ID: testIssue, Title: "Fennec feedback"}},
				{ID: "own-comment", Body: "our approved reply", User: person{ID: "person"}, CreatedAt: created, Issue: issue{ID: testIssue, Title: "Fennec feedback"}},
			}, "")
		default:
			t.Errorf("unexpected query: %s", request.Query)
			return nil
		}
	})
	var output bytes.Buffer
	if err := client.Poll(context.Background(), options, &output); err != nil {
		t.Fatal(err)
	}
	if output.Len() != 0 || issueCalls != 0 {
		t.Fatal("first poll must baseline without replay")
	}
	created = time.Now().UTC()
	if err := client.Poll(context.Background(), options, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Count(strings.TrimSpace(output.String()), "\n") != 1 || !strings.Contains(output.String(), "original body") || issueCalls != 2 {
		t.Fatalf("incomplete events: %s (%d pages)", output.String(), issueCalls)
	}
	if strings.Contains(output.String(), "our approved reply") || !strings.Contains(output.String(), "new comment") {
		t.Fatal("forwarded own reply")
	}
	output.Reset()
	if err := client.Poll(context.Background(), options, &output); err != nil {
		t.Fatal(err)
	}
	if output.Len() != 0 {
		t.Fatal("duplicate events")
	}
}

func TestPollFailurePreservesCheckpoint(t *testing.T) {
	for _, failure := range []string{"api", "writer", "cursor"} {
		t.Run(failure, func(t *testing.T) {
			home := t.TempDir()
			options := PollOptions{Home: home, Project: "project", Monitor: "linear", Team: testTeam, State: filepath.Join(home, "state.json")}
			active := false
			client := testClient(t, func(request apiRequest) any {
				if strings.Contains(request.Query, "viewer") {
					return identityData()
				}
				if strings.Contains(request.Query, "team(id:") {
					return map[string]any{"data": map[string]any{"team": map[string]string{"id": testTeam}}}
				}
				if strings.Contains(request.Query, "attachments(first:") {
					return map[string]any{"data": map[string]any{"issue": map[string]any{"attachments": map[string]any{"nodes": []any{}}}}}
				}
				if active && failure == "api" {
					return map[string]any{"errors": []any{map[string]any{"message": "secret lin_api_do_not_log"}}}
				}
				if strings.Contains(request.Query, "issues(first:") {
					next := ""
					if failure == "cursor" {
						next = "stuck"
					}
					return pageData("issues", []issue{{ID: testIssue, CreatedAt: time.Now().UTC(), Title: "feedback"}}, next)
				}
				return pageData("comments", []comment{}, "")
			})
			if err := client.Poll(context.Background(), options, io.Discard); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(options.State)
			active = true
			writer := io.Writer(io.Discard)
			if failure == "writer" {
				writer = brokenWriter{}
			}
			if err := client.Poll(context.Background(), options, writer); err == nil || strings.Contains(err.Error(), "lin_api_") {
				t.Fatalf("unexpected failure: %v", err)
			}
			after, _ := os.ReadFile(options.State)
			if !bytes.Equal(before, after) {
				t.Fatal("advanced checkpoint after failure")
			}
		})
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func TestAuthenticationAndPrivateConfig(t *testing.T) {
	client := testClient(t, func(apiRequest) any {
		return map[string]any{"errors": []any{map[string]any{"message": "lin_api_secret", "extensions": map[string]string{"code": "AUTHENTICATION_ERROR"}}}}
	})
	if _, err := client.Viewer(context.Background()); !errors.Is(err, ErrAuth) {
		t.Fatalf("authentication classification: %v", err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, ErrAuth) {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "private", "state.json")
	if err := privateJSON(path, map[string]string{"secret": "fixture"}); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestDraftRequiresActualApprovalAndSendsOnce(t *testing.T) {
	for _, action := range []string{"approve", "decline", "pending"} {
		t.Run(action, func(t *testing.T) {
			home := t.TempDir()
			store := board.Store{Home: home, Role: "cloud"}
			project, err := store.CreateProject(board.Project{Name: "Test"})
			if err != nil {
				t.Fatal(err)
			}
			writes := 0
			client := testClient(t, func(request apiRequest) any {
				if strings.Contains(request.Query, "viewer") {
					return identityData()
				}
				if strings.Contains(request.Query, "issue(id:") {
					return map[string]any{"data": map[string]any{"issue": issue{ID: testIssue, Identifier: "RT-1", Title: "Feedback", URL: "https://linear.app/test/issue/RT-1"}}}
				}
				if strings.Contains(request.Query, "commentCreate") {
					writes++
					return map[string]any{"data": map[string]any{"commentCreate": map[string]any{"success": true, "comment": map[string]string{"url": "https://linear.app/test/issue/RT-1#comment"}}}}
				}
				t.Errorf("unexpected query: %s", request.Query)
				return nil
			})
			var output bytes.Buffer
			input := fmtJSON(Draft{Action: "comment", IssueID: testIssue, Body: "Approved exact reply"})
			if err := client.Draft(context.Background(), home, project.ID, strings.NewReader(input), &output); err != nil {
				t.Fatal(err)
			}
			var receipt struct {
				Draft   string `json:"draft"`
				Message int    `json:"approval_message"`
			}
			json.Unmarshal(output.Bytes(), &receipt)
			if err := client.Send(context.Background(), home, project.ID, receipt.Draft, io.Discard); err == nil || writes != 0 {
				t.Fatal("sent without approval")
			}
			if action != "pending" {
				if _, err := store.SubmitForm(project.ID, receipt.Message, board.FormSubmission{Author: "person", Action: action}); err != nil {
					t.Fatal(err)
				}
			}
			err = client.Send(context.Background(), home, project.ID, receipt.Draft, io.Discard)
			if action == "approve" {
				if err != nil || writes != 1 {
					t.Fatalf("send: %v writes %d", err, writes)
				}
				if err := client.Send(context.Background(), home, project.ID, receipt.Draft, io.Discard); err != nil || writes != 1 {
					t.Fatalf("retried sent draft: %v", err)
				}
			} else if err == nil || writes != 0 {
				t.Fatal("sent rejected or pending draft")
			}
		})
	}
}

func fmtJSON(value any) string { data, _ := json.Marshal(value); return string(data) }

func TestAttachmentsNeverFetchArbitraryHosts(t *testing.T) {
	client := testClient(t, func(apiRequest) any { t.Fatal("unexpected API call"); return nil })
	event := buildEvent(MessageData{Source: "linear", MessageID: "id"}, "title", "![image](http://127.0.0.1/secret) ![image](https://uploads.linear.app.attacker.test/x) ![image](https://user@uploads.linear.app/x)")
	if err := client.attach(context.Background(), t.TempDir(), &event); err != nil {
		t.Fatal(err)
	}
	for _, file := range event.Attachments {
		if file.Path != "" {
			t.Fatal("downloaded unsafe attachment")
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (transport roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestAttachmentBytesUseMonitorStateProtocol(t *testing.T) {
	directory := t.TempDir()
	client := &Client{key: "lin_api_private", http: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "uploads.linear.app" || request.Header.Get("Authorization") != "lin_api_private" {
			t.Fatal("unexpected credential destination")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/pdf"}}, Body: io.NopCloser(strings.NewReader("original PDF bytes"))}, nil
	})}}
	event := buildEvent(MessageData{Source: "linear", Kind: "comment", MessageID: "comment"}, "Feedback", "[report](https://uploads.linear.app/workspace/report.pdf)")
	if err := client.attach(context.Background(), directory, &event); err != nil {
		t.Fatal(err)
	}
	if len(event.Attachments) != 1 || event.Attachments[0].Name != "report.pdf" {
		t.Fatalf("missing file: %+v", event.Attachments)
	}
	file := event.Attachments[0]
	if !strings.HasPrefix(file.Path, directory+string(filepath.Separator)) {
		t.Fatal("file escaped state directory")
	}
	data, err := os.ReadFile(file.Path)
	if err != nil || string(data) != "original PDF bytes" {
		t.Fatal("changed attachment bytes")
	}
	encoded := fmtJSON(event)
	if !strings.Contains(encoded, `"attachments":[{"name":"report.pdf"`) || strings.Contains(encoded, "lin_api_private") {
		t.Fatalf("invalid event payload: %s", encoded)
	}
}

func TestChangedAccountAndUncertainSendStayBlocked(t *testing.T) {
	for _, scenario := range []string{"account", "uncertain"} {
		t.Run(scenario, func(t *testing.T) {
			home := t.TempDir()
			store := board.Store{Home: home, Role: "cloud"}
			project, err := store.CreateProject(board.Project{Name: "Test"})
			if err != nil {
				t.Fatal(err)
			}
			changed := false
			writes := 0
			client := testClient(t, func(request apiRequest) any {
				if strings.Contains(request.Query, "viewer") {
					if changed && scenario == "account" {
						return map[string]any{"data": map[string]any{"viewer": map[string]any{"id": "other-person", "organization": map[string]string{"id": "workspace"}}}}
					}
					return identityData()
				}
				if strings.Contains(request.Query, "issue(id:") {
					return map[string]any{"data": map[string]any{"issue": issue{ID: testIssue, Title: "Feedback"}}}
				}
				if strings.Contains(request.Query, "commentCreate") {
					writes++
					return map[string]any{"errors": []any{map[string]string{"message": "unavailable"}}}
				}
				t.Fatal("unexpected operation")
				return nil
			})
			var output bytes.Buffer
			if err := client.Draft(context.Background(), home, project.ID, strings.NewReader(fmtJSON(Draft{Action: "comment", IssueID: testIssue, Body: "Exact reply"})), &output); err != nil {
				t.Fatal(err)
			}
			var receipt struct {
				Draft   string `json:"draft"`
				Message int    `json:"approval_message"`
			}
			json.Unmarshal(output.Bytes(), &receipt)
			if _, err := store.SubmitForm(project.ID, receipt.Message, board.FormSubmission{Author: "person", Action: "approve"}); err != nil {
				t.Fatal(err)
			}
			changed = true
			for attempt := 0; attempt < 2; attempt++ {
				if err := client.Send(context.Background(), home, project.ID, receipt.Draft, io.Discard); err == nil {
					t.Fatal("unsafe send succeeded")
				}
			}
			if scenario == "account" && writes != 0 || scenario == "uncertain" && writes != 1 {
				t.Fatalf("wrong mutation count: %d", writes)
			}
		})
	}
}

func TestSetupUsesExistingMonitorRuntime(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home, Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	client := testClient(t, func(request apiRequest) any {
		if strings.Contains(request.Query, "viewer") {
			return identityData()
		}
		return map[string]any{"data": map[string]any{"team": map[string]string{"id": testTeam}}}
	})
	if err := client.Setup(context.Background(), home, project.ID, "linear-feedback", ConfigPath(home), testTeam, "", "", "Fennec", io.Discard); err != nil {
		t.Fatal(err)
	}
	watchers, err := store.Watchers(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	monitor := watchers.Find("linear-feedback")
	if monitor != nil && !strings.Contains(monitor.Watch.Run, shellQuote(filepath.Join(home, ".fen", "linear", "bin", "fennec-terminal"))) {
		t.Fatalf("monitor uses a mutable installation path: %s", monitor.Watch.Run)
	}
	if monitor == nil || monitor.Connection != "connected" || monitor.Service != "linear" || monitor.State != board.WatcherActive || !strings.Contains(monitor.Watch.Run, "--title-contains 'Fennec'") {
		t.Fatalf("invalid monitor: %+v", monitor)
	}
	if err := client.Setup(context.Background(), home, project.ID, "linear-feedback", ConfigPath(home), testTeam, "", "", "Fennec", io.Discard); err == nil {
		t.Fatal("silently replaced existing monitor")
	}
}

func TestPinnedExecutableSurvivesInstallReplacement(t *testing.T) {
	home := t.TempDir()
	source := filepath.Join(home, "installed")
	if err := os.WriteFile(source, []byte("current linear implementation"), 0700); err != nil {
		t.Fatal(err)
	}
	pinned, err := pinExecutable(home, source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("older terminal without linear"), 0700); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(pinned)
	if err != nil || string(content) != "current linear implementation" {
		t.Fatalf("pinned executable changed: %q, %v", content, err)
	}
}
