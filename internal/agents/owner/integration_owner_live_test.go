package owner

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/integration"
)

func TestLiveOwnerReadsIntegrationWithoutAWorker(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_OWNER_INTEGRATION") == "" {
		t.Skip("set FENNEC_LIVE_OWNER_INTEGRATION=1 to run the real owner and Discord Integration")
	}
	conversation := os.Getenv("FENNEC_LIVE_DISCORD_CONVERSATION")
	if conversation == "" {
		t.Fatal("FENNEC_LIVE_DISCORD_CONVERSATION is required")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	s, p := setup(t)
	s.Now = nil
	var mu sync.Mutex
	integrationCalls, imageCalls := 0, 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, "http://"+magpieAddr+r.URL.Path, bytes.NewReader(body))
		req.Header = r.Header.Clone()
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if r.URL.Path == "/v1/chat/completions" {
			var a chatReply
			json.Unmarshal(out, &a)
			mu.Lock()
			for _, choice := range a.Choices {
				for _, call := range choice.Message.ToolCalls {
					if call.Function.Name == "integration" {
						integrationCalls++
					}
				}
			}
			if bytes.Contains(body, []byte(`"image_url"`)) {
				imageCalls++
			}
			mu.Unlock()
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(out)
	}))
	defer proxy.Close()
	addr := proxy.Listener.Addr().String()
	m := NewMagpie()
	if pin := os.Getenv("FENNEC_LIVE_OWNER_MODEL"); pin != "" {
		m.models, m.model = []string{pin}, pin
	}
	m.client = magpieClient(func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runOwner(t, ctx, Runner{Store: s, Magpie: m, Agenda: AgendaConfig{Off: true}, IntegrationCall: func(ctx context.Context, project, service, action string, params map[string]any) (any, error) {
		return integration.CallForProject(ctx, home, project, service, action, params)
	}})
	text := `Use the integration tool exactly once now: service=discord, action=read, conversation=` + conversation + `, limit=50. Read the current history directly. Report the latest text message and describe the newest image or images in that conversation. The tool result is followed by a user message containing its decoded images inline; inspect those images directly and describe their visible content. Do not create a thread or delegate any part.`
	if _, err := s.PostMain(p.ID, "shiqimei", text, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 4*time.Minute, func() bool {
		c, _ := s.Main(p.ID)
		return len(c.MainPending()) == 0 && len(readUsage(t, s, p.ID)) > 0
	})
	channel, _ := s.Main(p.ID)
	var replies []string
	for _, message := range channel.Messages {
		if message.Agent {
			replies = append(replies, message.Body)
		}
	}
	mu.Lock()
	calls, withImages := integrationCalls, imageCalls
	mu.Unlock()
	if calls == 0 || len(replies) == 0 || strings.TrimSpace(strings.Join(replies, "")) == "" {
		t.Fatalf("integration calls=%d replies=%q", calls, replies)
	}
	if requests, _ := s.Requests(p.ID); len(requests) != 0 {
		t.Fatalf("owner delegated to %d worker threads", len(requests))
	}
	if withImages == 0 {
		t.Fatalf("the owner did not receive Discord images inline; replies=%q", replies)
	}
	answer := strings.ToLower(strings.Join(replies, "\n"))
	for _, failure := range []string{"couldn't view", "could not view", "can't see", "can't tell", "broken format", "invalid image", "malformed", "wasn't decoded"} {
		if strings.Contains(answer, failure) {
			t.Fatalf("owner did not describe the supplied images: %q", replies)
		}
	}
	t.Logf("owner integration calls=%d image-bearing model calls=%d replies=%q", calls, withImages, replies)
}
