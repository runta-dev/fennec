package localssh

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

func startDrainTestServer(t *testing.T, dir string, clientKey gossh.PublicKey, drain *RelayDrain) (addr string, cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "authorized_keys"), gossh.MarshalAuthorizedKey(clientKey), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	inReader, inWriter := io.Pipe()
	outReader, outWriter := io.Pipe()
	broker := NewBroker(dir, outWriter)
	broker.Drain = drain

	// Closed, not sent on: both a test and this helper's cleanup wait for the
	// server to stop, and a single value left the second wait hanging until
	// the package timed out (FEN-828).
	serverDone := make(chan struct{})
	go func() {
		_ = RunWithApproval(ctx, dir, inReader, outWriter, false, broker)
		outWriter.Close()
		inWriter.Close()
		close(serverDone)
	}()

	addrCh := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(outReader)
		for scanner.Scan() {
			var ev Event
			if json.Unmarshal(scanner.Bytes(), &ev) == nil && ev.Type == "listening" {
				addrCh <- ev.Address
			}
		}
	}()

	select {
	case addr = <-addrCh:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("localssh server did not start listening")
	}
	t.Cleanup(func() {
		cancel()
		inWriter.Close()
		<-serverDone
	})
	return addr, cancel, serverDone
}

func dialDrainSSHClient(t *testing.T, conn net.Conn, identity gossh.Signer) *gossh.Client {
	t.Helper()
	c, chans, reqs, err := gossh.NewClientConn(conn, "127.0.0.1", &gossh.ClientConfig{
		User:            "fennec",
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(identity)},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh handshake failed: %v", err)
	}
	client := gossh.NewClient(c, chans, reqs)
	t.Cleanup(func() { client.Close() })
	return client
}

func TestRelayDrainPreservesInFlightCommandAndTransferWithoutDuplicateExecution(t *testing.T) {
	dir := t.TempDir()
	identity := newSigner(t)
	drain := NewRelayDrain()
	addr, cancelServer, serverDone := startDrainTestServer(t, dir, identity.PublicKey(), drain)

	// Wire serveResidentRelayWithDrain through a synthetic cloud bridge pair so
	// we exercise both the resident relay forwarder and localssh.RunWithApproval.
	relayCtx, cancelRelay := context.WithCancel(context.Background())
	t.Cleanup(cancelRelay)

	parked := make(chan net.Conn, 16)
	relayDone := make(chan error, 1)
	go func() {
		relayDone <- serveResidentRelayWithDrain(relayCtx, func(ctx context.Context) (net.Conn, error) {
			cloudEnd, macEnd := net.Pipe()
			select {
			case parked <- cloudEnd:
				return macEnd, nil
			case <-ctx.Done():
				cloudEnd.Close()
				macEnd.Close()
				return nil, ctx.Err()
			}
		}, addr, drain)
	}()
	t.Cleanup(func() { cancelRelay(); <-relayDone })

	claimBridge := func() net.Conn {
		t.Helper()
		for {
			select {
			case conn := <-parked:
				if _, err := conn.Write([]byte{'H'}); err != nil {
					conn.Close()
					continue
				}
				var ack [1]byte
				if _, err := io.ReadFull(conn, ack[:]); err != nil || ack[0] != 'A' {
					conn.Close()
					continue
				}
				return conn
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for parked bridge")
			}
		}
	}

	cmdClient := dialDrainSSHClient(t, claimBridge(), identity)
	transferClient := dialDrainSSHClient(t, claimBridge(), identity)

	counterFile := filepath.Join(dir, "executions.log")
	transferCounter := filepath.Join(dir, "transfer_executions.log")
	startedFile := filepath.Join(dir, "started")
	transferStartedFile := filepath.Join(dir, "transfer_started")

	// 1. Long-running command: records execution once, signals started, streams
	// multi-line output across the upgrade drain window, and exits 0.
	longCmd := fmt.Sprintf(
		"echo run >> %q && touch %q && for i in 1 2 3 4 5; do echo tick-$i; sleep 0.15; done",
		counterFile, startedFile,
	)

	// 2. In-progress transfer: streams 256 KiB through stdin->stdout while
	// recording execution once, verifying full byte integrity across drain.
	payload := bytes.Repeat([]byte("fennec-upgrade-transfer-payload-0123456789abcdef\n"), 5200)
	wantHash := sha256.Sum256(payload)
	transferCmd := fmt.Sprintf("echo xfer >> %q && touch %q && cat", transferCounter, transferStartedFile)

	var wg sync.WaitGroup
	var longOut, transferOut bytes.Buffer
	var longErr, transferErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		sess, err := cmdClient.NewSession()
		if err != nil {
			longErr = err
			return
		}
		defer sess.Close()
		sess.Stdout = &longOut
		longErr = sess.Run(longCmd)
	}()

	go func() {
		defer wg.Done()
		sess, err := transferClient.NewSession()
		if err != nil {
			transferErr = err
			return
		}
		defer sess.Close()
		stdin, err := sess.StdinPipe()
		if err != nil {
			transferErr = err
			return
		}
		sess.Stdout = &transferOut
		if err := sess.Start(transferCmd); err != nil {
			transferErr = err
			return
		}
		// Trickle payload in chunks so the transfer spans the drain window.
		const chunk = 16384
		for off := 0; off < len(payload); off += chunk {
			end := min(off+chunk, len(payload))
			if _, err := stdin.Write(payload[off:end]); err != nil {
				transferErr = err
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		stdin.Close()
		transferErr = sess.Wait()
	}()

	// Wait until both the long command and transfer are actively running on Mac.
	waitFile := func(path string) {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(path); err == nil {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", path)
	}
	waitFile(startedFile)
	waitFile(transferStartedFile)

	// Trigger planned upgrade shutdown drain while both are in flight.
	result := drain.Drain(5 * time.Second)
	// Complete teardown of retiring daemon after drain finishes.
	cancelRelay()
	cancelServer()
	<-serverDone

	wg.Wait()

	if longErr != nil {
		t.Fatalf("long command failed across upgrade drain: %v (stdout=%q)", longErr, longOut.String())
	}
	wantLongOut := "tick-1\ntick-2\ntick-3\ntick-4\ntick-5\n"
	if longOut.String() != wantLongOut {
		t.Fatalf("long command stdout mismatch: got %q, want %q", longOut.String(), wantLongOut)
	}

	if transferErr != nil {
		t.Fatalf("in-progress transfer failed across upgrade drain: %v", transferErr)
	}
	gotHash := sha256.Sum256(transferOut.Bytes())
	if gotHash != wantHash {
		t.Fatalf("transfer payload corrupted: got %d bytes (%s), want %d bytes (%s)",
			transferOut.Len(), hex.EncodeToString(gotHash[:]), len(payload), hex.EncodeToString(wantHash[:]))
	}

	// Verify neither command nor transfer executed more than once.
	cmdLines := strings.Split(strings.TrimSpace(string(mustReadFile(t, counterFile))), "\n")
	if len(cmdLines) != 1 {
		t.Fatalf("long command executed %d times; want strictly 1", len(cmdLines))
	}
	xferLines := strings.Split(strings.TrimSpace(string(mustReadFile(t, transferCounter))), "\n")
	if len(xferLines) != 1 {
		t.Fatalf("transfer executed %d times; want strictly 1", len(xferLines))
	}

	if result.Initial != 2 || result.Preserved != 2 || result.Interrupted != 0 || result.TimedOut {
		t.Fatalf("unexpected drain result: %+v", result)
	}
}

func TestRelayDrainTimesOutAndReportsInterruptedCommands(t *testing.T) {
	dir := t.TempDir()
	identity := newSigner(t)
	drain := NewRelayDrain()
	addr, cancelServer, serverDone := startDrainTestServer(t, dir, identity.PublicKey(), drain)

	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client := dialDrainSSHClient(t, conn, identity)

	startedFile := filepath.Join(dir, "sleep_started")
	errCh := make(chan error, 1)
	go func() {
		sess, err := client.NewSession()
		if err != nil {
			errCh <- err
			return
		}
		defer sess.Close()
		errCh <- sess.Run(fmt.Sprintf("touch %q && sleep 30", startedFile))
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(startedFile); err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	result := drain.Drain(250 * time.Millisecond)
	cancelServer()
	<-serverDone

	if result.Initial != 1 || result.Preserved != 0 || result.Interrupted != 1 || !result.TimedOut {
		t.Fatalf("unexpected timed-out drain result: %+v", result)
	}
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatalf("expected timed-out command to be interrupted, got nil error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interrupted command did not terminate after server cancel")
	}
}

func TestRelayDrainIdleReturnsImmediately(t *testing.T) {
	drain := NewRelayDrain()
	started := time.Now()
	result := drain.Drain(5 * time.Second)
	if elapsed := time.Since(started); elapsed > 200*time.Millisecond {
		t.Fatalf("idle drain took %v; want immediate return", elapsed)
	}
	if result.Initial != 0 || result.Preserved != 0 || result.Interrupted != 0 || result.TimedOut {
		t.Fatalf("unexpected idle drain result: %+v", result)
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
