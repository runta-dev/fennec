package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"strings"
	"testing"
)

// Vectors from the Python helper this replaced (vm-vnc.py), so the port
// answers Tart's VNC challenge exactly as before.
func TestVNCAuthResponseMatchesThePythonHelper(t *testing.T) {
	for _, tc := range []struct {
		password  string
		challenge []byte
		want      string
	}{
		{"tart1234", seq(0, 16), "e188c86343147cf65da74625fa62ede0"},
		{"x", seq(100, 16), "d475af857145ad73086bf41f89c34e9f"},
	} {
		got, err := vncAuthResponse(tc.password, tc.challenge)
		if err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(got) != tc.want {
			t.Errorf("%q: got %x, want %s", tc.password, got, tc.want)
		}
	}
}

func seq(start byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = start + byte(i)
	}
	return out
}

func TestKeysRefuseWhatTartDrops(t *testing.T) {
	for _, spec := range []string{"Home", "Cmd+Page_Down", "0xff55"} {
		if _, err := combo(spec); err == nil || !strings.Contains(err.Error(), "fennec-test-slot key") {
			t.Errorf("%s: got %v, want a pointer to fennec-test-slot key", spec, err)
		}
	}
	got, err := combo("Cmd+Option+F5")
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint32{0xFFE9, 0xFFE7, 0xFFC2}; !equal(got, want) {
		t.Errorf("Cmd+Option+F5 = %x, want %x", got, want)
	}
	if got, _ := combo("+"); !equal(got, []uint32{'+'}) {
		t.Errorf("+ = %x", got)
	}
}

func TestTypeHoldsShiftForShiftedCharacters(t *testing.T) {
	if steps := typeSteps('a'); len(steps) != 2 {
		t.Errorf("a: %v", steps)
	}
	steps := typeSteps('!')
	if len(steps) != 4 || steps[0].sym != 0xFFE1 || !steps[0].down || steps[3].sym != 0xFFE1 || steps[3].down {
		t.Errorf("!: %v", steps)
	}
}

func equal(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// fakeServer plays a Tart-like VNC server: type 2 auth, a 2x1 desktop that
// is resized to 3x1 through ExtendedDesktopSize before the first frame.
func fakeServer(t *testing.T, password string, received *bytes.Buffer) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		w := func(v any) { binary.Write(conn, binary.BigEndian, v) }
		r := func(n int) []byte { b := make([]byte, n); io.ReadFull(conn, b); return b }
		conn.Write([]byte("RFB 003.008\n"))
		r(12)
		w([]byte{1, 2})
		r(1)
		challenge := seq(7, 16)
		conn.Write(challenge)
		want, _ := vncAuthResponse(password, challenge)
		if !bytes.Equal(r(16), want) {
			w(uint32(1))
			return
		}
		w(uint32(0))
		r(1)
		w([2]uint16{2, 1})
		w(make([]byte, 16))
		w(uint32(4))
		conn.Write([]byte("tart"))
		if got := r(20); !bytes.Equal(got, []byte{0, 0, 0, 0, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0}) {
			t.Errorf("SetPixelFormat = %v, want little-endian BGRX", got)
			return
		}
		r(16) // SetEncodings with 3 encodings
		if got := r(10); got[0] != 3 {
			return
		}
		w([]byte{2})          // Bell is skipped
		w([]byte{0, 0, 0, 1}) // update, one rectangle
		w([4]uint16{0, 0, 3, 1})
		w(int32(-308))
		w([]byte{1, 0, 0, 0})
		w(make([]byte, 16))
		if got := r(10); got[0] != 3 || binary.BigEndian.Uint16(got[6:]) != 3 {
			return
		}
		w([]byte{0, 0, 0, 1})
		w([4]uint16{0, 0, 3, 1})
		w(int32(0))
		conn.Write([]byte{0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 0})
		io.Copy(received, conn)
	}()
	return listener.Addr().String()
}

func TestScreenshotFollowsAResizeAndReturnsOpaquePixels(t *testing.T) {
	var received bytes.Buffer
	host, port, _ := net.SplitHostPort(fakeServer(t, "tart1234", &received))
	c, err := dial(host, port, "tart1234")
	if err != nil {
		t.Fatal(err)
	}
	defer c.conn.Close()
	frame, err := c.screenshot()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Bounds().Dx() != 3 || frame.Bounds().Dy() != 1 {
		t.Fatalf("size %v", frame.Bounds())
	}
	if want := []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255}; !bytes.Equal(frame.Pix, want) {
		t.Errorf("pixels %v, want %v", frame.Pix, want)
	}
}

func TestWrongPasswordFails(t *testing.T) {
	var received bytes.Buffer
	host, port, _ := net.SplitHostPort(fakeServer(t, "right", &received))
	if _, err := dial(host, port, "wrong"); err == nil || !strings.Contains(err.Error(), "auth failed") {
		t.Fatalf("got %v", err)
	}
}
