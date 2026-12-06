package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/terminalstream"
)

func startMockBoardServer(t testing.TB, ctx context.Context, handler http.Handler, dials *atomic.Int64) *terminalstream.Transport {
	t.Helper()
	serverIn, clientIn := io.Pipe()
	serverOut, clientOut := io.Pipe()
	t.Cleanup(func() {
		clientIn.Close()
		serverOut.Close()
		serverIn.Close()
		clientOut.Close()
	})
	go terminalstream.ServeWithSockets(ctx, serverIn, clientOut, nil, nil, nil, nil, func(ctx context.Context, target string) (net.Conn, error) {
		if target != terminalstream.SocketBoard {
			return nil, fmt.Errorf("unexpected target %s", target)
		}
		if dials != nil {
			dials.Add(1)
		}
		client, server := net.Pipe()
		listener := &oneConnListener{conn: server, done: make(chan struct{})}
		srv := &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       time.Minute,
			WriteTimeout:      time.Minute,
			IdleTimeout:       30 * time.Second,
		}
		srv.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateClosed {
				listener.Close()
			}
		}
		stop := context.AfterFunc(ctx, func() { srv.Close(); server.Close(); client.Close(); listener.Close() })
		go func() { defer stop(); _ = srv.Serve(listener) }()
		return client, nil
	})
	transport, err := startTestTransport(ctx, clientIn, serverOut)
	if err != nil {
		t.Fatal(err)
	}
	return transport
}

func TestBoardClientPoolsKeepAliveConnections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var dials atomic.Int64
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	transport := startMockBoardServer(t, ctx, handler, &dials)
	s := &daemonServices{ctx: ctx, channel: &terminalChannel{ctx: ctx, transport: transport}}
	client := boardClient{s: s}

	const calls = 12
	for i := 0; i < calls; i++ {
		timing := &boardTiming{}
		data, err := client.call(withBoardTiming(ctx, timing), http.MethodGet, "/v1/projects", nil)
		if err != nil {
			t.Fatalf("call %d failed: %v", i, err)
		}
		if string(data) != `{"ok":true}` {
			t.Fatalf("call %d unexpected body %s", i, data)
		}
		if got := timing.String(); !strings.Contains(got, "stalled_in=none") {
			t.Fatalf("call %d timing missing completed phases: %s", i, got)
		}
	}
	if got := dials.Load(); got != 1 {
		t.Fatalf("expected 1 pooled keep-alive socket dial for %d sequential requests, got %d", calls, got)
	}
}

func TestBoardClientSeparatesLongPollFromShortGets(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var dials atomic.Int64
	longPollStarted := make(chan struct{})
	releaseLongPoll := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.RequestURI(), "wait_ms=") {
			select {
			case <-longPollStarted:
			default:
				close(longPollStarted)
			}
			select {
			case <-releaseLongPoll:
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, `{"stamp":"aaaaaaaaaaaaaaaaaaaaaaaa","heads":{}}`)
			return
		}
		_, _ = io.WriteString(w, `{"projects":[]}`)
	})
	transport := startMockBoardServer(t, ctx, handler, &dials)
	s := &daemonServices{ctx: ctx, channel: &terminalChannel{ctx: ctx, transport: transport}}
	client := boardClient{s: s}

	lpDone := make(chan error, 1)
	go func() {
		_, err := client.call(ctx, http.MethodGet, "/v1/main/heads?since=&wait_ms=20000", nil)
		lpDone <- err
	}()
	<-longPollStarted

	// Short GETs must run cleanly and reuse their own pooled connection while
	// the long-poll holds its separate connection open.
	for i := 0; i < 6; i++ {
		if _, err := client.call(ctx, http.MethodGet, "/v1/projects", nil); err != nil {
			t.Fatalf("short GET %d failed while long-poll active: %v", i, err)
		}
	}
	close(releaseLongPoll)
	if err := <-lpDone; err != nil {
		t.Fatalf("long-poll failed: %v", err)
	}
	// 1 dial for the long-poll transport + 1 dial for the short-GET transport.
	if got := dials.Load(); got != 2 {
		t.Fatalf("expected 2 dials (1 long-poll + 1 pooled short-GET), got %d", got)
	}
}

func TestBoardClientRotatesOnTransportChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var dialsA, dialsB atomic.Int64
	trA := startMockBoardServer(t, ctx, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"which":"A"}`)
	}), &dialsA)
	trB := startMockBoardServer(t, ctx, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"which":"B"}`)
	}), &dialsB)

	ch := &terminalChannel{ctx: ctx, transport: trA}
	s := &daemonServices{ctx: ctx, channel: ch}
	client := boardClient{s: s}

	got, err := client.call(ctx, http.MethodGet, "/v1/projects", nil)
	if err != nil || string(got) != `{"which":"A"}` {
		t.Fatalf("first transport: %s %v", got, err)
	}

	// Simulate reconnect rotating the channel's active terminalstream.Transport.
	ch.mu.Lock()
	ch.transport = trB
	ch.mu.Unlock()

	got, err = client.call(ctx, http.MethodGet, "/v1/projects", nil)
	if err != nil || string(got) != `{"which":"B"}` {
		t.Fatalf("rotated transport: %s %v", got, err)
	}
	if dialsA.Load() != 1 || dialsB.Load() != 1 {
		t.Fatalf("expected 1 dial per transport, got A=%d B=%d", dialsA.Load(), dialsB.Load())
	}
}

func TestBoardClientLocalPoolReusesAndRotatesScope(t *testing.T) {
	home := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &daemonServices{home: home, ctx: ctx, user: "owner"}
	s.config.RuntimeID = "machine-a"
	storeA := s.localBoard()
	if _, err := storeA.CreateProject(board.Project{Name: "ProjA"}); err != nil {
		t.Fatal(err)
	}
	client := boardClient{s: s, local: true}
	for i := 0; i < 4; i++ {
		raw, err := client.call(ctx, http.MethodGet, "/v1/projects", nil)
		if err != nil {
			t.Fatalf("local call %d failed: %v", i, err)
		}
		var list []board.Project
		if json.Unmarshal(raw, &list) != nil || len(list) != 1 || list[0].Name != "ProjA" {
			t.Fatalf("unexpected local projects: %s", raw)
		}
	}

	// Rotate scope to machine-b and ensure cached local transport does not serve A.
	s.config.RuntimeID = "machine-b"
	raw, err := client.call(ctx, http.MethodGet, "/v1/projects", nil)
	if err != nil {
		t.Fatalf("rotated local call failed: %v", err)
	}
	var list []board.Project
	if json.Unmarshal(raw, &list) != nil || len(list) != 0 {
		t.Fatalf("expected empty project list after scope rotation, got %s", raw)
	}
}

func BenchmarkBoardClientRemoteShortGET(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var dials atomic.Int64
	payload := []byte(`{"at":1,"revision":"abc","items":[{"number":1,"title":"Benchmark"}]}`)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	})
	transport := startMockBoardServer(b, ctx, handler, &dials)
	s := &daemonServices{ctx: ctx, channel: &terminalChannel{ctx: ctx, transport: transport}}
	client := boardClient{s: s}

	// Warm one call so steady-state request latency is measured.
	if _, err := client.call(ctx, http.MethodGet, "/v1/projects", nil); err != nil {
		b.Fatal(err)
	}
	dialsBefore := dials.Load()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := client.call(ctx, http.MethodGet, "/v1/projects", nil); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(dials.Load()-dialsBefore)/float64(max(b.N, 1)), "dials/op")
}

func BenchmarkBoardClientLocalShortGET(b *testing.B) {
	home := b.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &daemonServices{home: home, ctx: ctx}
	store := s.localBoard()
	if _, err := store.CreateProject(board.Project{Name: "Bench"}); err != nil {
		b.Fatal(err)
	}
	client := boardClient{s: s, local: true}
	if _, err := client.call(ctx, http.MethodGet, "/v1/projects", nil); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := client.call(ctx, http.MethodGet, "/v1/projects", nil); err != nil {
			b.Fatal(err)
		}
	}
}
