package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/terminalstream"
)

// FEN-764: a cloud board read made while the daemon is still connecting
// (every install restarts it) waits for the channel and is answered, instead
// of failing at once with "Connecting to the cloud computer".
func TestCloudBoardReadWaitsForTheChannelWhileConnecting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	serverInput, clientInput := io.Pipe()
	serverOutput, clientOutput := io.Pipe()
	defer clientInput.Close()
	defer serverOutput.Close()
	go terminalstream.ServeWithSockets(ctx, serverInput, clientOutput, nil, nil, nil, nil, func(ctx context.Context, target string) (net.Conn, error) {
		local, remote := net.Pipe()
		go func() {
			defer remote.Close()
			request, err := http.ReadRequest(bufio.NewReader(remote))
			if err != nil {
				return
			}
			body := `{"at":1,"revision":"r","items":[]}`
			if target != terminalstream.SocketBoard || request.URL.Path != "/v1/projects/p/requests/index" {
				body = `{}`
			}
			io.WriteString(remote, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n"+body)
		}()
		return local, nil
	})
	transport, err := startTestTransport(ctx, clientInput, serverOutput)
	if err != nil {
		t.Fatal(err)
	}
	s := &daemonServices{}
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.mu.Lock()
		s.channel = &terminalChannel{ctx: ctx, transport: transport}
		s.channelSetLocked()
		s.mu.Unlock()
	}()
	started := time.Now()
	data, err := boardClient{s: s}.call(ctx, http.MethodGet, "/v1/projects/p/requests/index", nil)
	if err != nil {
		t.Fatalf("read during connecting failed instead of waiting: %v", err)
	}
	var page struct{ Revision string }
	if json.Unmarshal(data, &page) != nil || page.Revision != "r" {
		t.Fatalf("unexpected answer %s", data)
	}
	if took := time.Since(started); took < 250*time.Millisecond || took > 5*time.Second {
		t.Fatalf("answered after %s; want right after the channel came", took)
	}
}

// A channel that never comes still ends the call, with the retryable
// "Connecting" fault, once the wait is over.
func TestCloudBoardReadGivesUpAfterTheWait(t *testing.T) {
	defer func(wait time.Duration) { cloudChannelWait = wait }(cloudChannelWait)
	cloudChannelWait = 200 * time.Millisecond
	started := time.Now()
	_, err := boardClient{s: &daemonServices{}}.call(context.Background(), http.MethodGet, "/v1/projects/p/requests/index", nil)
	fault, ok := err.(*control.Fault)
	if !ok || fault.Code != "not_ready" || !fault.Retryable {
		t.Fatalf("want a retryable not_ready fault, got %v", err)
	}
	if took := time.Since(started); took < 150*time.Millisecond || took > 3*time.Second {
		t.Fatalf("gave up after %s, want about %s", took, cloudChannelWait)
	}
}
