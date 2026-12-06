//go:build darwin || linux

package runta

import (
	"context"
	"math/rand"
	"net"
	"strconv"
	"testing"

	"fennec/internal/proptest"
	"golang.org/x/sys/unix"
)

// A descriptor is dialed and passed only when the allow policy accepts the
// destination; a missing or refusing policy fails before any connection.
func TestPropertyFDPassDialsOnlyDestinationsThePolicyAllows(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pair[0])
	defer unix.Close(pair[1])
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		var allow func(string, string) bool
		allowed := false
		switch r.Intn(5) {
		case 0:
		case 1:
			allow, allowed = func(string, string) bool { return true }, true
		case 2:
			allow = func(string, string) bool { return false }
		case 3:
			allowedPort := proptest.Pick(r, port, "22", strconv.Itoa(1+r.Intn(65535)))
			allow, allowed = func(_, p string) bool { return p == allowedPort }, allowedPort == port
		default:
			allowedHost := proptest.Pick(r, "127.0.0.1", "gateway.runta.dev", "100.64.0.1")
			allow, allowed = func(h, _ string) bool { return h == allowedHost }, allowedHost == "127.0.0.1"
		}
		err := DialAndPassSSHFD(context.Background(), "127.0.0.1", port, allow, r.Intn(2) == 0, pair[1])
		if allowed != (err == nil) {
			t.Fatalf("policy allows=%v: err=%v", allowed, err)
		}
		if err != nil {
			return
		}
		oob := make([]byte, unix.CmsgSpace(4))
		_, oobn, _, _, err := unix.Recvmsg(pair[0], make([]byte, 1), oob, 0)
		if err != nil {
			t.Fatal(err)
		}
		msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
		if err != nil || len(msgs) != 1 {
			t.Fatalf("control messages %d: %v", len(msgs), err)
		}
		fds, err := unix.ParseUnixRights(&msgs[0])
		if err != nil || len(fds) != 1 {
			t.Fatalf("passed descriptors %v: %v", fds, err)
		}
		unix.Close(fds[0])
	})
}
