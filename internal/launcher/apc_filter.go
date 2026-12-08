package launcher

import (
	"io"
	"os"
)

// Terminal.app does not implement APC strings: it swallows ESC _ but prints
// the body, so a Kitty graphics probe from a cloud agent
// (ESC _ G i=31,s=1,v=1,a=q,t=d,f=24;AAAA ESC \) shows up as
// "Gi=31,…,f=24;AAAA" on the prompt line. Measured on Terminal 488 (macOS
// 27.0.1): the cursor advances by exactly the body's 31 columns and no reply
// comes back (FEN-1205). Terminals that do implement APC keep receiving it.
func viewerStdout() io.Writer {
	return outputFor(os.Getenv("TERM_PROGRAM"), os.Stdout)
}

func outputFor(program string, stdout io.Writer) io.Writer {
	if program == "Apple_Terminal" {
		return &apcFilter{Writer: stdout}
	}
	return stdout
}

type apcState uint8

const (
	apcGround  apcState = iota
	apcEscape           // ESC held, not yet known to start an APC
	apcBody             // inside ESC _ … (dropped)
	apcBodyEsc          // ESC inside the body: ST if followed by '\'
)

// apcFilter drops complete and split APC strings (ESC _ … ESC \) and passes
// every other byte through unchanged and in order. Bodies are dropped as they
// stream, so a large image costs no memory. Only a trailing ESC is held until
// the next write tells whether it starts an APC.
type apcFilter struct {
	Writer io.Writer
	state  apcState
	buf    []byte
}

func (f *apcFilter) Write(data []byte) (int, error) {
	out := f.buf[:0]
	for i := 0; i < len(data); i++ {
		b := data[i]
		switch f.state {
		case apcGround:
			if b == 0x1b {
				f.state = apcEscape
			} else {
				out = append(out, b)
			}
		case apcEscape:
			switch b {
			case '_':
				f.state = apcBody
			case 0x1b:
				out = append(out, 0x1b)
			default:
				out = append(out, 0x1b, b)
				f.state = apcGround
			}
		case apcBody:
			if b == 0x1b {
				f.state = apcBodyEsc
			}
		case apcBodyEsc:
			if b == '\\' {
				f.state = apcGround
			} else {
				// ESC not followed by '\' cancels the string and starts a
				// new sequence (ECMA-48): handle it as a fresh ESC. A second
				// ESC replaces the cancelling one, which is dropped with the
				// string.
				f.state = apcEscape
				if b != 0x1b {
					i--
				}
			}
		}
	}
	f.buf = out
	if len(out) > 0 {
		if _, err := f.Writer.Write(out); err != nil {
			return 0, err
		}
	}
	return len(data), nil
}
