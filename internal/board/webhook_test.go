package board

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fennec/internal/publichttp"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSessionStatus(test *testing.T) {
	for _, sample := range []struct {
		request Request
		want    string
	}{
		{Request{Status: Working}, "working"},
		{Request{Status: Review}, "idle"},
		{Request{Status: Resolved}, "idle"},
		{Request{Status: Done}, "idle"},
		{Request{Status: NeedsYou}, "idle"},
		{Request{Status: "needs-you"}, "idle"},
		{Request{Status: NeedsYou, FailureCode: FailureCodeStopped}, "stopped"},
		{Request{Status: Resolved, Runs: []Run{{State: "stopped"}}}, "stopped"},
		{Request{Status: "stopped"}, "stopped"},
		{Request{Status: Failed}, "failed"},
		{Request{Status: Failed, FailureCode: FailureCodeNoAgent, Runs: []Run{{State: "stopped"}}}, "failed"},
		{Request{Status: Unknown}, "failed"},
	} {
		if got := sample.request.SessionStatus(); got != sample.want {
			test.Errorf("status %q, failure %q: got %q, want %q", sample.request.Status, sample.request.FailureCode, got, sample.want)
		}
	}
}

func TestSessionSummaryExcludesOtherTurnsAndUserInput(test *testing.T) {
	request := Request{Author: "codex", Session: "new", Messages: []Message{
		{Author: "codex", Body: "Task"},
		{Agent: "claude", RunID: "old", Body: "Old report"},
		{Author: "claude", FollowUp: true, Body: "New instructions"},
	}}
	if summary := request.SessionSummary(); summary != "" {
		test.Fatalf("stale report: %q", summary)
	}
}

func TestWebhookDelivery(t *testing.T) {
	for _, tc := range []struct {
		auth     string
		statuses []int
		ok       bool
	}{
		{"hmac", []int{503, 429, 204}, true}, {"bearer", []int{200}, true}, {"bearer", []int{400}, false}, {"hmac", []int{500, 500, 500}, false},
	} {
		var count atomic.Int32
		h := webhookEndpoint{Config: WebhookConfig{Auth: tc.auth, Secret: "test-key"}}
		j := newWebhookJob(h, "session.idle", time.Now(), map[string]any{"summary": "hello <world>"})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || string(raw) != string(j.Body) || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Fennec-Delivery-Id") != j.ID || r.Header.Get("X-Fennec-Event") != j.Event {
				t.Error("bad webhook envelope")
			}
			sig := r.Header.Get("X-Fennec-Signature")
			if tc.auth == "bearer" {
				if r.Header.Get("Authorization") != "Bearer test-key" || sig != "" {
					t.Error("bad bearer")
				}
			} else {
				ts, hash, ok := strings.Cut(strings.TrimPrefix(sig, "t="), ",v1=")
				_, err := strconv.ParseInt(ts, 10, 64)
				mac := hmac.New(sha256.New, []byte("test-key"))
				mac.Write(append([]byte(ts+"."), raw...))
				if err != nil || !ok || hash != fmt.Sprintf("%x", mac.Sum(nil)) || r.Header.Get("Authorization") != "" {
					t.Error("bad signature")
				}
			}
			i := int(count.Add(1)) - 1
			if i >= len(tc.statuses) {
				t.Error("extra attempt")
				return
			}
			w.WriteHeader(tc.statuses[i])
		}))
		j.Endpoint.Config.URL = server.URL
		ok := j.deliver(t.Context(), server.Client(), time.Millisecond)
		server.Close()
		if ok != tc.ok || int(count.Load()) != len(tc.statuses) {
			t.Fatalf("delivery %v after %d attempts", ok, count.Load())
		}
	}
}

func TestWebhookRejectsPrivateDestinations(t *testing.T) {
	for _, addr := range []string{"http://example.org", "https://localhost", "https://user:pass@example.org", "https://127.0.0.1", "https://[::ffff:10.0.0.1]", "https://169.254.169.254", "https://[fe80::1]", "https://100.64.0.1", "https://[fc00::1]"} {
		if (&WebhookConfig{URL: addr}).Validate() == nil {
			t.Errorf("accepted %s", addr)
		}
	}
	_, err := publichttp.Client(time.Second).Get("https://localhost:12345")
	if !errors.Is(err, publichttp.ErrBlocked) {
		t.Fatalf("resolved loopback: %v", err)
	}
}

// Only the test transport substitutes the loopback receiver for a public URL.
type webhookReceiver struct {
	url       *url.URL
	transport http.RoundTripper
}

func (w webhookReceiver) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.URL.Scheme, req.URL.Host = w.url.Scheme, w.url.Host
	return w.transport.RoundTrip(req)
}

func TestWebhookBoardOutbox(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Webhooks"})
	if err != nil {
		t.Fatal(err)
	}
	c := WebhookConfig{URL: "https://example.org/private-url", Secret: "private-key"}
	r, err := s.CreateRequestWith(p.ID, "me", "Title", "Body", nil, Choice{webhook: &c})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CompleteWithKey(p.ID, r.Number, r.Session, r.Agent, strings.Repeat("a", 5000), Resolved, "key"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CompleteWithKey(p.ID, r.Number, r.Session, r.Agent, "repeat", Resolved, "key"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Change(p.ID, r.Number, Resolved); err != nil {
		t.Fatal(err)
	}
	hooks, err := s.webhooks()
	if err != nil || len(hooks) != 0 {
		t.Fatal("one-shot not consumed")
	}
	files, err := os.ReadDir(s.webhookOutbox())
	if err != nil || len(files) != 1 {
		t.Fatalf("outbox: %d %v", len(files), err)
	}
	info, _ := files[0].Info()
	if info.Mode().Perm() != 0600 {
		t.Error("outbox permissions")
	}
	exchange, err := s.Sync(Exchange{})
	data, _ := json.Marshal(exchange)
	if err != nil || len(exchange.Events) == 0 || strings.Contains(string(data), "private-") {
		t.Fatal("replica secret leak or read error", err)
	}
	received := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if json.NewDecoder(r.Body).Decode(&payload) != nil {
			t.Error("bad JSON")
		}
		received <- payload
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go s.runWebhooks(ctx, &http.Client{Transport: webhookReceiver{target, http.DefaultTransport}})
	select {
	case m := <-received:
		if m["workspace_id"] != p.ID || m["thread_id"] != p.Key+"-1" || m["session_id"] != r.ExecutionSession() || m["event"] != "session.idle" || m["previous_status"] != Working || m["status"] != "idle" || len(m["summary"].(string)) != 4096 || uuid.Validate(m["delivery_id"].(string)) != nil {
			t.Fatal("incorrect session payload")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("outbox not delivered")
	}
}

func queuedWebhookJobs(test *testing.T, store Store) []webhookJob {
	test.Helper()
	files, err := os.ReadDir(store.webhookOutbox())
	if err != nil {
		test.Fatal(err)
	}
	jobs := make([]webhookJob, len(files))
	for index, file := range files {
		if err := readJSON(filepath.Join(store.webhookOutbox(), file.Name()), &jobs[index]); err != nil {
			test.Fatal(err)
		}
	}
	return jobs
}

func TestWebhookStoredSubscriptionsNotifyOncePerTurn(test *testing.T) {
	defaults := []string{"idle", "failed", "stopped"}
	for _, sample := range []struct {
		name   string
		stored []string
		want   []string
	}{
		{"default", nil, defaults},
		{"idle", []string{"idle"}, []string{"idle"}},
		{"legacy", []string{"review", "resolved", "needs-you", "failed", "stopped"}, defaults},
		{"resolved only", []string{"resolved"}, []string{"idle"}},
		{"needs-you only", []string{"needs-you"}, []string{"idle"}},
	} {
		test.Run(sample.name, func(test *testing.T) {
			store := testStore(test)
			project, err := store.CreateProject(Project{Name: "Stored"})
			if err != nil {
				test.Fatal(err)
			}
			hook := webhookEndpoint{ID: uuid.NewString(), Config: WebhookConfig{URL: "https://example.org/hook", Events: sample.stored}}
			if err := writeJSON(store.webhookPath(), []webhookEndpoint{hook}); err != nil {
				test.Fatal(err)
			}
			request, err := store.CreateRequest(project.ID, "me", "Title", "Body")
			if err != nil {
				test.Fatal(err)
			}
			report, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "Finished", Resolved)
			if err != nil || report.Status != Review {
				test.Fatalf("report: %s, %v", report.Status, err)
			}
			closed, err := store.Change(project.ID, request.Number, Resolved)
			if err != nil || closed.Status != Resolved {
				test.Fatalf("close: %s, %v", closed.Status, err)
			}
			jobs := queuedWebhookJobs(test, store)
			if len(jobs) != 1 || jobs[0].Event != "session.idle" {
				test.Fatalf("expected only one idle delivery, got %d jobs", len(jobs))
			}
			var body map[string]any
			if json.Unmarshal(jobs[0].Body, &body) != nil || body["status"] != "idle" || body["previous_status"] != "working" || body["summary"] != "Finished" || body["waiting_question"] != nil {
				test.Fatalf("idle payload: %s", jobs[0].Body)
			}
			hooks, err := store.webhooks()
			if err != nil || len(hooks) != 1 || !slices.Equal(hooks[0].Config.Events, sample.want) {
				test.Fatalf("expected persistent subscription to %v: %v", sample.want, err)
			}
		})
	}
}

func TestWebhookWorkingOptIn(test *testing.T) {
	store := testStore(test)
	project, err := store.CreateProject(Project{Name: "Starts"})
	if err != nil {
		test.Fatal(err)
	}
	if _, err := store.addWebhook(WebhookConfig{URL: "https://example.org", Events: []string{"working"}}, Request{}); err != nil {
		test.Fatal(err)
	}
	request, err := store.CreateRequest(project.ID, "me", "Title", "Body")
	if err != nil {
		test.Fatal(err)
	}
	if _, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "First report", Resolved); err != nil {
		test.Fatal(err)
	}
	if _, err := store.Continue(project.ID, request.Number, "me", "Next turn"); err != nil {
		test.Fatal(err)
	}
	previous := map[string]int{}
	for _, job := range queuedWebhookJobs(test, store) {
		var body map[string]any
		if json.Unmarshal(job.Body, &body) != nil || job.Event != "session.working" || body["status"] != "working" || body["summary"] != nil {
			test.Fatalf("working payload: %s", job.Body)
		}
		previous[body["previous_status"].(string)]++
	}
	if len(previous) != 2 || previous[""] != 1 || previous["idle"] != 1 {
		test.Fatal(previous)
	}
}

func TestWebhookWaitingAndStop(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.addWebhook(WebhookConfig{Workspace: p.ID, URL: "https://example.org"}, Request{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequest(p.ID, "me", "Title", "Body")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Reconcile(p.ID, 1, r.Session, "live"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Ask(p.ID, 1, r.Session); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "one", "two"} {
		if _, err = s.SetQuestion(p.ID, 1, r.Session, Question{ID: id, Text: "Continue?"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Stop(p.ID, 1, "me", StopOnly); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Stopped(p.ID, 1, r.ExecutionSession()); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, job := range queuedWebhookJobs(t, s) {
		var body map[string]any
		if json.Unmarshal(job.Body, &body) != nil || job.Event != "session."+body["status"].(string) {
			t.Fatalf("incorrect event: %s", job.Body)
		}
		counts[job.Event]++
		switch job.Event {
		case "session.idle":
			question, ok := body["waiting_question"].(map[string]any)
			if !ok || question["id"] != "one" || question["text"] != "Continue?" || body["previous_status"] != "working" {
				t.Fatalf("missing first prompt: %s", job.Body)
			}
		case "session.stopped":
			if body["previous_status"] != "idle" || body["waiting_question"] != nil {
				t.Fatalf("stop payload: %s", job.Body)
			}
		}
	}
	if len(counts) != 2 || counts["session.idle"] != 1 || counts["session.stopped"] != 1 {
		t.Fatal(counts)
	}
}

func TestWebhookReplicaDelivery(t *testing.T) {
	cloud, mac := testStore(t), testStore(t)
	cloud.Role, mac.Role = "cloud", "local"
	p, err := cloud.CreateProject(Project{Name: "Remote"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := cloud.CreateProject(Project{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []WebhookConfig{{Events: []string{Failed}}, {Workspace: other.ID}, {Workspace: p.ID, Events: []string{SessionIdle}}} {
		c.URL = "https://example.org/hook"
		if _, err := cloud.addWebhook(c, Request{}); err != nil {
			t.Fatal(err)
		}
	}
	r, err := cloud.CreateRequestWith(p.ID, "me", "Local", "Work", nil, Choice{Location: "local"})
	if err != nil {
		t.Fatal(err)
	}
	exchange(t, cloud, mac)
	if _, err := mac.Reconcile(p.ID, r.Number, r.Session, "finished"); err != nil {
		t.Fatal(err)
	}
	exchange(t, mac, cloud)
	exchange(t, mac, cloud)
	files, _ := os.ReadDir(cloud.webhookOutbox())
	local, _ := os.ReadDir(mac.webhookOutbox())
	if len(files) != 1 || len(local) != 0 {
		t.Fatalf("cloud %d local %d", len(files), len(local))
	}
	var j webhookJob
	if err := readJSON(filepath.Join(cloud.webhookOutbox(), files[0].Name()), &j); err != nil || j.Event != "session.failed" || !strings.Contains(string(j.Body), "ended without a result") {
		t.Fatal("missing failure")
	}
}
