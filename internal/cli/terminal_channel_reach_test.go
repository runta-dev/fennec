package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/connectivity"
	"fennec/internal/terminalstream"
	"io"
	"testing"
	"time"
)

func TestConnectionStatusRequiresProtocolReadinessAndRecovers(t *testing.T) {
	now := time.Now()
	channel := &terminalChannel{downSince: now.Add(-unreachableAfter), err: errors.New("connection refused"), connectionFailed: true}
	if got := channel.connectionStatus(now); got != "unreachable" {
		t.Fatal(got)
	}
	channel.connectionFailed = false
	if got := channel.connectionStatus(now); got != "session_unavailable" {
		t.Fatal(got)
	}
	serverRead, clientWrite := io.Pipe()
	clientRead, serverWrite := io.Pipe()
	defer serverRead.Close()
	defer serverWrite.Close()
	channel.transport = terminalstream.StartPipes(clientWrite, clientRead)
	defer channel.transport.Abort()
	channel.err = nil
	if got := channel.connectionStatus(now); got != "connecting" {
		t.Fatalf("unconfirmed handshake counted as ready: %s", got)
	}
	go json.NewEncoder(serverWrite).Encode(terminalstream.Frame{Type: "ready", Version: terminalstream.ProtocolVersion})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := channel.transport.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	channel.err = errors.New("stale error")
	if got := channel.connectionStatus(now); got != "ready" {
		t.Fatalf("old error masked current protocol: %s", got)
	}
	channel.transport.Abort()
	if got := channel.connectionStatus(now); got != "session_unavailable" {
		t.Fatalf("closed channel was treated as connected: %s", got)
	}
	services := &daemonServices{epoch: 2, channel: channel}
	if got := services.cloudConnection(1); got != "" {
		t.Fatalf("old account received connection state: %s", got)
	}
}

func TestChannelReportsUnreachableOnlyAfterAPersistentOutage(t *testing.T) {
	now := time.Now()
	channel := &terminalChannel{connectionFailed: true, err: errors.New("connection refused")}
	if channel.connectionStatus(now) != "connecting" {
		t.Fatal("a channel that never lost a connection is unreachable")
	}
	channel.downSince = now.Add(-unreachableAfter / 2)
	if channel.connectionStatus(now) != "connecting" {
		t.Fatal("a brief reconnect was reported as unreachable")
	}
	channel.downSince = now.Add(-unreachableAfter)
	if channel.connectionStatus(now) != "unreachable" {
		t.Fatal("a persistent outage was not reported")
	}
	// An offline Mac is reported as offline instead.
	online := false
	channel.network = connectivity.NewMonitor(func() bool { return online }, time.Hour)
	channel.network.Refresh()
	if channel.connectionStatus(now) != "offline" {
		t.Fatal("an offline Mac reported its computer unreachable")
	}
}
