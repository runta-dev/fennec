package localssh

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

func TestCloudExpiryDoesNotCloseClaimedBridgeOrLastReserve(t *testing.T) {
	now := time.Now()
	var pool []parkedRelayBridge
	var peers []net.Conn
	for range 3 {
		local, peer := net.Pipe()
		defer local.Close()
		defer peer.Close()
		pool = append(pool, parkedRelayBridge{Conn: local, parkedAt: now.Add(-cloudBridgeIdleLimit)})
		peers = append(peers, peer)
	}
	claimed := pool[0]
	pool = pool[1:]
	pool = retireIdleRelayBridge(pool, now)
	if len(pool) != 1 {
		t.Fatalf("remaining bridges: %d", len(pool))
	}
	if _, err := peers[1].Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expired parked bridge remained open: %v", err)
	}
	pool = retireIdleRelayBridge(pool, now.Add(time.Hour))
	if len(pool) != 1 {
		t.Fatal("expired the last reserve")
	}
	for index, conn := range []net.Conn{claimed.Conn, pool[0].Conn} {
		peer := peers[index*2]
		peer.SetReadDeadline(time.Now().Add(time.Second))
		go conn.Write([]byte{'F'})
		var marker [1]byte
		if _, err := io.ReadFull(peer, marker[:]); err != nil || marker[0] != 'F' {
			t.Fatalf("claimed or reserved bridge was closed: %v", err)
		}
	}
}

func TestCloudClaimRejectsExpiredBridgeBeforeForwardingAgentBytes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridges, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer bridges.Close()
	agents, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer agents.Close()
	done := make(chan error, 1)
	go func() { done <- serveRelayListeners(ctx, bridges, agents) }()
	connect := func(address string) net.Conn {
		t.Helper()
		conn, err := net.DialTimeout("tcp", address, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	stale := connect(bridges.Addr().String())
	fresh := connect(bridges.Addr().String())
	agent := connect(agents.Addr().String())
	if _, err := agent.Write([]byte("command-not-replayed")); err != nil {
		t.Fatal(err)
	}
	var marker [1]byte
	if _, err := io.ReadFull(stale, marker[:]); err != nil || marker[0] != 'H' {
		t.Fatalf("missing acknowledged handoff: %q %v", marker, err)
	}
	stale.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	if _, err := stale.Read(marker[:]); err == nil {
		t.Fatal("forwarded agent bytes before bridge acknowledgement")
	} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
		t.Fatalf("unexpected pre-ack read: %v", err)
	}
	stale.Close()
	if _, err := io.ReadFull(fresh, marker[:]); err != nil || marker[0] != 'H' {
		t.Fatalf("did not claim replacement bridge: %q %v", marker, err)
	}
	if _, err := fresh.Write([]byte{'A'}); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, len("command-not-replayed"))
	if _, err := io.ReadFull(fresh, payload); err != nil || string(payload) != "command-not-replayed" {
		t.Fatalf("agent bytes lost or changed: %q %v", payload, err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("relay did not stop")
	}
}

func TestUpdatedCloudForwardsLegacyMacWithoutAcknowledgement(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridges, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer bridges.Close()
	agents, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer agents.Close()
	done := make(chan error, 1)
	go func() { done <- serveRelayListeners(ctx, bridges, agents, legacyRelayRevision) }()
	bridge, err := net.DialTimeout("tcp", bridges.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	bridge.SetDeadline(time.Now().Add(3 * time.Second))
	agent, err := net.DialTimeout("tcp", agents.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	agent.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := agent.Write([]byte("command")); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, len("Fcommand"))
	if _, err := io.ReadFull(bridge, payload); err != nil || string(payload) != "Fcommand" {
		t.Fatalf("legacy Mac cannot receive command: %q %v", payload, err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("legacy relay did not stop")
	}
}
