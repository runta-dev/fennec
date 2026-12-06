package terminalstate

import (
	"bytes"
	"fmt"
	"math/rand"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"fennec/internal/proptest"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Whatever reporting modes a detached TUI left on and whatever reports it left
// queued, restoring turns every mode off, shows the cursor on the main screen,
// discards the queued input and puts the saved termios back.
func TestPropertyRestoreLeavesNoTUIStateBehind(t *testing.T) {
	modes := []string{"9", "1000", "1001", "1002", "1003", "1004", "1005", "1006", "1015", "1016", "2004", "1049", "2026"}
	privateMode := regexp.MustCompile(`\x1b\[\?(\d+)([hl])`)
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		master, tty, err := pty.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer master.Close()
		defer tty.Close()
		saved, err := term.MakeRaw(int(tty.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		state := map[string]string{"25": proptest.Pick(r, "h", "l")}
		var tui strings.Builder
		for _, mode := range modes {
			if r.Intn(2) == 0 {
				state[mode] = "h"
				tui.WriteString("\x1b[?" + mode + "h")
			}
		}
		var queued bytes.Buffer
		for i := 0; i < 1+r.Intn(6); i++ {
			queued.WriteString(proptest.Pick(r, "\x1b[I", "\x1b[O", fmt.Sprintf("\x1b[<%d;%d;%dM", r.Intn(64), 1+r.Intn(200), 1+r.Intn(60)), "\x1b[200~"+proptest.Word(r, 8)+"\x1b[201~", "\x1b[?1;2c", proptest.Word(r, 5)))
		}
		if _, err := master.Write(queued.Bytes()); err != nil {
			t.Fatal(err)
		}
		poll := []unix.PollFd{{Fd: int32(tty.Fd()), Events: unix.POLLIN}}
		if n, err := unix.Poll(poll, 1000); err != nil || n == 0 {
			t.Fatal("reports not queued", err)
		}
		var output bytes.Buffer
		if err := Restore(tty, &output, saved); err != nil {
			t.Fatal(err)
		}
		for _, match := range privateMode.FindAllStringSubmatch(tui.String()+output.String(), -1) {
			state[match[1]] = match[2]
		}
		for _, mode := range modes {
			if state[mode] == "h" {
				t.Fatalf("mode %s left on after restore wrote %q", mode, output.String())
			}
		}
		if state["25"] != "h" {
			t.Fatalf("cursor left hidden after restore wrote %q", output.String())
		}
		if restored, err := term.GetState(int(tty.Fd())); err != nil || !reflect.DeepEqual(restored, saved) {
			t.Fatal("termios not restored", err)
		}
		again, err := term.MakeRaw(int(tty.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		defer term.Restore(int(tty.Fd()), again)
		poll[0].Revents = 0
		if n, err := unix.Poll(poll, 0); err != nil || n != 0 {
			t.Fatalf("queued %q survived restore", queued.String())
		}
	})
}
