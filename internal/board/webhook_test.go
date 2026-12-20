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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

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
		j := newWebhookJob(h, "session.review", time.Now(), map[string]any{"summary": "hello <world>"})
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
	c := WebhookConfig{URL: "https://example.org/private-url", Secret: "private-key", Events: []string{Review, Resolved}}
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
		if m["workspace_id"] != p.ID || m["thread_id"] != p.Key+"-1" || m["session_id"] != r.ExecutionSession() || m["event"] != "session.review" || m["previous_status"] != Working || m["status"] != Review || len(m["summary"].(string)) != 4096 || uuid.Validate(m["delivery_id"].(string)) != nil {
			t.Fatal("incorrect session payload")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("outbox not delivered")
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
	files, _ := os.ReadDir(s.webhookOutbox())
	counts := map[string]int{}
	for _, f := range files {
		var j webhookJob
		if err = readJSON(filepath.Join(s.webhookOutbox(), f.Name()), &j); err != nil {
			t.Fatal(err)
		}
		counts[j.Event]++
		if j.Event == "session.needs_you" && !strings.Contains(string(j.Body), "Continue?") {
			t.Error("missing prompt")
		}
	}
	if len(files) != 3 || counts["session.needs_you"] != 2 || counts["session.stopped"] != 1 {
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
	for _, c := range []WebhookConfig{{Events: []string{Failed}}, {Workspace: other.ID}, {Workspace: p.ID, Events: []string{Resolved}}} {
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
