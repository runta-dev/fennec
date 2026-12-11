//go:build linux

package cli

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestFenDisabledDoesNotReadOrConnect(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	directory := filepath.Join(home, ".config/fennec/fenbase")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", "config.credentials.json"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(`{broken`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FENBASE_CONFIG", filepath.Join(directory, "config.json"))
	t.Setenv("FENBASE_CONTEXT", "old")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("FENBASE_URI", "fennec://alice:pw@"+listener.Addr().String()+"/demo")
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if _, err := syscall.InotifyAddWatch(fd, directory, syscall.IN_OPEN|syscall.IN_ACCESS); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{"--help", "login", "login --name work -", "logout", "logout old", "attach", "attach id", "attach --json id", "attach --context old id", "context list", "call status", "admin dashboard", "fenbase admin dashboard", "fenbase login -"} {
		// Dispatch must neither read experimental files nor dial a server. The
		// legacy --fenbase entry intentionally retains main's explicit dial path.
		_, _ = fenbaseDispatch(strings.Fields(args), io.Discard)
	}
	var events [4096]byte
	if n, err := syscall.Read(fd, events[:]); n > 0 || err != syscall.EAGAIN {
		t.Fatalf("experimental config accessed: n=%d err=%v", n, err)
	}
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	connection, err := listener.Accept()
	if err == nil {
		connection.Close()
		t.Fatal("experimental connection while disabled")
	}
	if e, ok := err.(net.Error); !ok || !e.Timeout() {
		t.Fatal(err)
	}
}
