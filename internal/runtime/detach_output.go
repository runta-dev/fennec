package runtime

import (
	"bytes"
	"fennec/internal/terminalnotice"
	"io"
	"strings"
)

// Replace only Herdr's complete, address-specific detach trailer. Keep PTY
// control sequences and arbitrary output intact, including split writes.
//
// Herdr's "lost the core" trailer is swallowed too and sets lost: the core
// restarted (an hc upgrade, say) while its holder kept the terminal running,
// so Attach attaches again instead of ending the view.
type detachOutput struct {
	output         io.Writer
	address, id    string
	pending        []byte
	styled         bool
	suppressNotice bool
	lost           bool
}

func (w *detachOutput) Write(data []byte) (int, error) {
	size := len(data)
	w.pending = append(w.pending, data...)
	detached := []byte("\r\n[detached from " + w.address + "]\r\n")
	lost := []byte("\r\n[lost the core; it keeps " + w.address + " running: hc attach " + w.address + "]\r\n")
	for {
		at, marker := bytes.Index(w.pending, detached), detached
		if i := bytes.Index(w.pending, lost); i >= 0 && (at < 0 || i < at) {
			at, marker = i, lost
		}
		if at >= 0 {
			if _, err := w.output.Write(w.pending[:at]); err != nil {
				return 0, err
			}
			if bytes.Equal(marker, lost) {
				w.lost = true
			} else if !w.suppressNotice {
				message := strings.ReplaceAll(terminalnotice.Detached(w.id, w.styled), "\n", "\r\n")
				if w.styled {
					message = "\x1b[2K" + strings.ReplaceAll(message, "\r\n", "\r\n\x1b[2K")
				}
				if _, err := io.WriteString(w.output, "\r\n\r\n"+message+"\r\n"); err != nil {
					return 0, err
				}
			}
			w.pending = w.pending[at+len(marker):]
			continue
		}
		keep := 0
		for _, marker := range [][]byte{detached, lost} {
			for n := 1; n < len(marker) && n <= len(w.pending); n++ {
				if n > keep && bytes.Equal(w.pending[len(w.pending)-n:], marker[:n]) {
					keep = n
				}
			}
		}
		if _, err := w.output.Write(w.pending[:len(w.pending)-keep]); err != nil {
			return 0, err
		}
		w.pending = append([]byte(nil), w.pending[len(w.pending)-keep:]...)
		return size, nil
	}
}
func (w *detachOutput) Flush() {
	if len(w.pending) > 0 {
		_, _ = w.output.Write(w.pending)
		w.pending = nil
	}
}
