package terminalstate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func TestLiveKeyboardReset(t *testing.T) {
	if os.Getenv("FENNEC_TEST_TERMINAL") != "1" {
		t.Skip("requires a dedicated kitty-protocol terminal")
	}
	saved, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer Restore(os.Stdin, os.Stdout, saved)
	write := func(text string) {
		t.Helper()
		if _, err := fmt.Fprint(os.Stdout, text); err != nil {
			t.Fatal(err)
		}
	}
	read := func(want string) {
		t.Helper()
		var received []byte
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) && len(received) < len(want) {
			events := []unix.PollFd{{Fd: int32(os.Stdin.Fd()), Events: unix.POLLIN}}
			if _, err := unix.Poll(events, 100); errors.Is(err, unix.EINTR) {
				continue
			} else if err != nil {
				t.Fatal(err)
			}
			if events[0].Revents&unix.POLLIN == 0 {
				continue
			}
			buffer := make([]byte, 256)
			count, err := unix.Read(int(os.Stdin.Fd()), buffer)
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			received = append(received, buffer[:count]...)
		}
		if !bytes.Equal(received, []byte(want)) {
			t.Fatalf("terminal input: got %q, want %q", received, want)
		}
	}
	flags := func(want int) {
		t.Helper()
		write("\x1b[?u")
		read(fmt.Sprintf("\x1b[?%du", want))
	}
	flags(0)
	write("\x1b[=3;1u")
	flags(3)
	write(strings.ReplaceAll(Reset, resetKeyboard, ""))
	flags(3)
	for _, setup := range []string{
		"\x1b[=3;1u",
		"\x1b[>3u\x1b[>5u\x1b[=3;1u",
		"\x1b[>3u\x1b[?1049h\x1b[>5u\x1b[>3u",
	} {
		write(setup)
		flags(3)
		if err := Restore(os.Stdin, os.Stdout, saved); err != nil {
			t.Fatal(err)
		}
		if _, err := term.MakeRaw(int(os.Stdin.Fd())); err != nil {
			t.Fatal(err)
		}
		flags(0)
		write("\x1b[<u")
		flags(0)
		write("\x1b[?1049h\x1b[<u")
		flags(0)
		write("\x1b[?1049l")
	}
	write("\x1b[>31u")
	flags(31)
	write(Reset)
	flags(0)
	write("\x1b]2;FEN503_KEYS\x07")
	read("pi\rA\x01")
	write("\x1b]2;FEN503_DONE\x07")
}
