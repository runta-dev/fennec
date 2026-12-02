package owner

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type failingReplyTransport struct {
	base     http.RoundTripper
	failures atomic.Int32
	calls    atomic.Int32
}

func (transport *failingReplyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if strings.HasSuffix(request.URL.Path, "/chat/completions") {
		transport.calls.Add(1)
		if transport.failures.Add(-1) >= 0 {
			return nil, io.EOF
		}
	}
	return transport.base.RoundTrip(request)
}

func TestReplyEOFRetriesWithoutChannelNotice(t *testing.T) {
	for _, exhausted := range []bool{false, true} {
		t.Run(map[bool]string{false: "recovers", true: "exhausts"}[exhausted], func(t *testing.T) {
			previousFirst, previousMax := retryFirst, retryMax
			retryFirst, retryMax = 10*time.Millisecond, 20*time.Millisecond
			t.Cleanup(func() { retryFirst, retryMax = previousFirst, previousMax })
			store, project := setup(t)
			fake := newFakeMagpie(t)
			fake.answer = func(request *http.Request, query fakeRequest) map[string]any {
				if query.Messages[len(query.Messages)-1]["role"] == "tool" {
					return textAnswer("done")
				}
				return toolAnswer([2]string{"post", `{"text":"Recovered reply"}`})
			}
			magpie := fake.magpie()
			transport := &failingReplyTransport{base: magpie.client.Transport}
			transport.failures.Store(1)
			if exhausted {
				transport.failures.Store(100)
			}
			magpie.client.Transport = transport
			store.PostMain(project.ID, "person", "Please answer", false)
			ctx, cancel := context.WithCancel(context.Background())
			finished := make(chan error, 1)
			go func() { finished <- (Runner{Store: store, Magpie: magpie, Agenda: AgendaConfig{Off: true}}).Run(ctx) }()
			defer func() { cancel(); <-finished }()
			if exhausted {
				waitFor(t, 8*time.Second, func() bool { return transport.calls.Load() == 4 })
				time.Sleep(1200 * time.Millisecond)
				channel, _ := store.Main(project.ID)
				if transport.calls.Load() != 4 || len(channel.Messages) != 1 || len(channel.MainPending()) != 1 || channel.Working || channel.InFlight != nil {
					t.Fatalf("exhausted turn lost input or posted a failure: %+v; calls %d", channel, transport.calls.Load())
				}
				transport.failures.Store(0)
				store.PostMain(project.ID, "person", "Continue", false)
			}
			waitFor(t, 8*time.Second, func() bool {
				channel, _ := store.Main(project.ID)
				return len(channel.Messages) >= 2 && channel.Messages[len(channel.Messages)-1].Body == "Recovered reply" && channel.InFlight == nil
			})
			channel, _ := store.Main(project.ID)
			for _, message := range channel.Messages {
				if message.Agent && (message.Notice != "" || message.Body != "Recovered reply") {
					t.Fatalf("unexpected failure bubble: %+v", message)
				}
			}
		})
	}
}
