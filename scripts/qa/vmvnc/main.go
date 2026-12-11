// Command vmvnc is a zero-dependency RFB (VNC) client for Tart
// --vnc-experimental VMs, installed on Jarvis as ~/.local/bin/fennec-vm-vnc
// and driven by fennec-test-slot (scripts/qa/test-slot.sh).
//
//	fennec-vm-vnc <screenshot|click|dclick|rclick|move|type|key> <host> <port> <pass> [args...]
//
// It advertises Raw(0), DesktopSize(-223) and ExtendedDesktopSize(-308) so
// Apple Virtualization.framework VNC servers stay stable and deliver full
// 1920x1080 frames. (Ported from vm-vnc.py, FEN-1090/1094, for FEN-1102.)
package main

import (
	"crypto/des"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/bits"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Apple Virtualization.framework's VNC server (Tart --vnc-experimental) maps X
// keysyms to Mac keys its own way, verified with an in-guest key probe (FEN-1090):
//
//	Alt_L / Alt_R   -> Command (left 55 / right 54)
//	Meta_L / Meta_R -> Option  (left 58 / right 61)
//	Super_*, Hyper_*, Mode_switch, ISO_Level3_Shift -> dropped
//	Page_Up/Down, Home, End (and keypad variants)    -> dropped; the server also
//	closes the connection on the QEMU extended-key message, so no scancode path.
//
// fennec-test-slot sends combos with those four keys through an in-guest CGEvent
// instead (GUEST_KEYS there); this helper refuses them rather than drop them silently.
var keysyms = map[string]uint32{
	"Return": 0xFF0D, "Enter": 0xFF0D, "Tab": 0xFF09, "Escape": 0xFF1B, "Esc": 0xFF1B,
	"BackSpace": 0xFF08, "Delete": 0xFFFF, "Space": 0x0020, "space": 0x0020,
	"Left": 0xFF51, "Up": 0xFF52, "Right": 0xFF53, "Down": 0xFF54,
	"Shift_L": 0xFFE1, "Shift_R": 0xFFE2, "Shift": 0xFFE1,
	"Control_L": 0xFFE3, "Control_R": 0xFFE4, "Control": 0xFFE3, "Ctrl": 0xFFE3,
	// Command: the server's Alt keysyms.
	"Alt_L": 0xFFE9, "Alt_R": 0xFFEA, "Cmd": 0xFFE9, "Command": 0xFFE9, "Cmd_R": 0xFFEA,
	// Option: the server's Meta keysyms.
	"Meta_L": 0xFFE7, "Meta_R": 0xFFE8, "Option": 0xFFE7, "Option_L": 0xFFE7,
	"Option_R": 0xFFE8, "Opt": 0xFFE7,
	"Super_L": 0xFFEB, "Super_R": 0xFFEC,
}

func init() {
	for i := uint32(1); i <= 12; i++ {
		keysyms[fmt.Sprintf("F%d", i)] = 0xFFBD + i
	}
}

// shifted holds the characters typed with Shift on a US keyboard; `type`
// holds Shift_L for them.
const shifted = "ABCDEFGHIJKLMNOPQRSTUVWXYZ~!@#$%^&*()_+{}|:\"<>?"

var droppedNames = map[string]bool{"Page_Up": true, "Prior": true, "PgUp": true, "Page_Down": true,
	"Next": true, "PgDn": true, "Home": true, "End": true}
var droppedSyms = map[uint32]bool{0xFF50: true, 0xFF55: true, 0xFF56: true, 0xFF57: true,
	0xFF95: true, 0xFF9A: true, 0xFF9B: true, 0xFF9C: true}

func keysym(name string) (uint32, error) {
	dropped := fmt.Errorf("%s: Tart VNC drops this key; use `fennec-test-slot key`, which posts it inside the guest", name)
	if droppedNames[name] {
		return 0, dropped
	}
	if ks, ok := keysyms[name]; ok {
		return ks, nil
	}
	if r := []rune(name); len(r) == 1 {
		return uint32(r[0]), nil
	}
	ks, err := strconv.ParseUint(name, 0, 32)
	if err != nil {
		return 0, fmt.Errorf("unknown key %q: use a key name, one character, or a hex keysym like 0x2c", name)
	}
	if droppedSyms[uint32(ks)] {
		return 0, dropped
	}
	return uint32(ks), nil
}

// vncAuthResponse encrypts the 16-byte challenge with DES, keyed by the
// password's first 8 bytes with each byte's bits reversed (RFB type 2).
func vncAuthResponse(password string, challenge []byte) ([]byte, error) {
	key := make([]byte, 8)
	copy(key, password)
	for i, b := range key {
		key[i] = bits.Reverse8(b)
	}
	block, err := des.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 16)
	block.Encrypt(out[:8], challenge[:8])
	block.Encrypt(out[8:], challenge[8:16])
	return out, nil
}

type client struct {
	conn net.Conn
	w, h int
}

func dial(host, port, password string) (*client, error) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 15*time.Second)
	if err != nil {
		return nil, err
	}
	c := &client{conn: conn}
	if err := c.handshake(password); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

func (c *client) read(n int) ([]byte, error) {
	c.conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	buf := make([]byte, n)
	if got, err := io.ReadFull(c.conn, buf); err != nil {
		return nil, fmt.Errorf("RFB EOF (%d/%d): %w", got, n, err)
	}
	return buf, nil
}

func (c *client) write(parts ...any) error {
	for _, part := range parts {
		if err := binary.Write(c.conn, binary.BigEndian, part); err != nil {
			return err
		}
	}
	return nil
}

func (c *client) handshake(password string) error {
	if _, err := c.read(12); err != nil {
		return err
	}
	if _, err := c.conn.Write([]byte("RFB 003.008\n")); err != nil {
		return err
	}
	n, err := c.read(1)
	if err != nil {
		return err
	}
	types, err := c.read(int(n[0]))
	if err != nil {
		return err
	}
	if !strings.ContainsRune(string(types), 2) {
		return fmt.Errorf("RFB type 2 auth not offered: %v", types)
	}
	if err := c.write(uint8(2)); err != nil {
		return err
	}
	challenge, err := c.read(16)
	if err != nil {
		return err
	}
	response, err := vncAuthResponse(password, challenge)
	if err != nil {
		return err
	}
	if _, err := c.conn.Write(response); err != nil {
		return err
	}
	result, err := c.read(4)
	if err != nil {
		return err
	}
	if code := binary.BigEndian.Uint32(result); code != 0 {
		return fmt.Errorf("RFB auth failed: %d", code)
	}
	if err := c.write(uint8(1)); err != nil { // shared
		return err
	}
	init, err := c.read(24)
	if err != nil {
		return err
	}
	c.w, c.h = int(binary.BigEndian.Uint16(init[0:])), int(binary.BigEndian.Uint16(init[2:]))
	if _, err := c.read(int(binary.BigEndian.Uint32(init[20:]))); err != nil {
		return err
	}
	// Request native little-endian BGRX (red_shift=16, green_shift=8, blue_shift=0).
	// Virtualization.framework sends BGRX even when asked for RGBX; requesting
	// its native format keeps the wire contract and decoder consistent.
	if err := c.write(uint8(0), [3]uint8{},
		[4]uint8{32, 24, 0, 1}, [3]uint16{255, 255, 255}, [3]uint8{16, 8, 0}, [3]uint8{}); err != nil {
		return err
	}
	// Encodings: Raw(0), DesktopSize(-223), ExtendedDesktopSize(-308).
	return c.write(uint8(2), uint8(0), uint16(3), [3]int32{0, -223, -308})
}

func (c *client) pointer(x, y int, mask uint8) error {
	return c.write(uint8(5), mask, uint16(x), uint16(y))
}

func (c *client) key(sym uint32, down bool) error {
	flag := uint8(0)
	if down {
		flag = 1
	}
	return c.write(uint8(4), flag, uint16(0), sym)
}

func (c *client) requestFrame() error {
	return c.write(uint8(3), uint8(0), [4]uint16{0, 0, uint16(c.w), uint16(c.h)})
}

// screenshot asks for one full non-incremental frame and returns it, opaque.
func (c *client) screenshot() (*image.RGBA, error) {
	if err := c.requestFrame(); err != nil {
		return nil, err
	}
	fb := image.NewRGBA(image.Rect(0, 0, c.w, c.h))
	for range 16 {
		kind, err := c.read(1)
		if err != nil {
			return nil, err
		}
		switch kind[0] {
		case 0: // FramebufferUpdate
			head, err := c.read(3)
			if err != nil {
				return nil, err
			}
			got := false
			for range int(binary.BigEndian.Uint16(head[1:])) {
				r, err := c.read(12)
				if err != nil {
					return nil, err
				}
				x, y := int(binary.BigEndian.Uint16(r[0:])), int(binary.BigEndian.Uint16(r[2:]))
				w, h := int(binary.BigEndian.Uint16(r[4:])), int(binary.BigEndian.Uint16(r[6:]))
				switch enc := int32(binary.BigEndian.Uint32(r[8:])); enc {
				case 0:
					raw, err := c.read(w * h * 4)
					if err != nil {
						return nil, err
					}
					for row := range h {
						if y+row >= c.h || x >= c.w {
							continue
						}
						dst := fb.Pix[fb.PixOffset(x, y+row) : fb.PixOffset(x, y+row)+min(w, c.w-x)*4]
						src := raw[row*w*4:]
						// Decode BGRX at the wire boundary, before PNG encoding.
						for i := 0; i < len(dst); i += 4 {
							dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 255
						}
					}
					got = true
				case -223, -308:
					if enc == -308 {
						screens, err := c.read(4)
						if err != nil {
							return nil, err
						}
						if _, err := c.read(int(screens[0]) * 16); err != nil {
							return nil, err
						}
					}
					c.w, c.h = w, h
					fb = image.NewRGBA(image.Rect(0, 0, c.w, c.h))
					if err := c.requestFrame(); err != nil {
						return nil, err
					}
				default:
					return nil, fmt.Errorf("unsupported RFB encoding: %d", enc)
				}
			}
			if got {
				for i := 3; i < len(fb.Pix); i += 4 {
					fb.Pix[i] = 255
				}
				return fb, nil
			}
		case 3: // ServerCutText
			head, err := c.read(7)
			if err != nil {
				return nil, err
			}
			if _, err := c.read(int(binary.BigEndian.Uint32(head[3:]))); err != nil {
				return nil, err
			}
		case 2: // Bell
		}
	}
	return nil, errors.New("did not receive framebuffer pixels")
}

func pause(ms int) { time.Sleep(time.Duration(ms) * time.Millisecond) }

func run(c *client, cmd string, args []string) error {
	xy := func() (int, int, error) {
		if len(args) < 2 {
			return 0, 0, fmt.Errorf("%s needs x y", cmd)
		}
		x, err := strconv.Atoi(args[0])
		if err != nil {
			return 0, 0, err
		}
		y, err := strconv.Atoi(args[1])
		return x, y, err
	}
	click := func(x, y int, mask uint8, gaps ...int) error {
		for i, m := range []uint8{0, mask, 0} {
			if err := c.pointer(x, y, m); err != nil {
				return err
			}
			if i < len(gaps) {
				pause(gaps[i])
			}
		}
		return nil
	}
	switch cmd {
	case "screenshot":
		if len(args) < 1 {
			return errors.New("screenshot needs an output path")
		}
		frame, err := c.screenshot()
		if err != nil {
			return err
		}
		file, err := os.Create(args[0])
		if err != nil {
			return err
		}
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(file, frame); err != nil {
			file.Close()
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
		fmt.Printf("%s %dx%d\n", args[0], frame.Bounds().Dx(), frame.Bounds().Dy())
	case "move":
		x, y, err := xy()
		if err != nil {
			return err
		}
		return c.pointer(x, y, 0)
	case "click", "rclick":
		x, y, err := xy()
		if err != nil {
			return err
		}
		mask := uint8(1)
		if cmd == "rclick" {
			mask = 4
		}
		return click(x, y, mask, 50, 50)
	case "dclick":
		x, y, err := xy()
		if err != nil {
			return err
		}
		for range 2 {
			if err := click(x, y, 1, 40, 40, 80); err != nil {
				return err
			}
		}
	case "type":
		for _, ch := range strings.Join(args, " ") {
			// The server maps a keysym to its key and ignores case and the
			// shifted symbol ('A' typed 'a', '!' typed '1'; FEN-1094), so
			// hold Shift ourselves for those.
			for _, s := range typeSteps(ch) {
				if err := c.key(s.sym, s.down); err != nil {
					return err
				}
				pause(s.ms)
			}
		}
	case "key":
		if len(args) < 1 {
			return errors.New("key needs a combo like Cmd+Shift+t")
		}
		syms, err := combo(args[0])
		if err != nil {
			return err
		}
		for _, s := range syms {
			if err := c.key(s, true); err != nil {
				return err
			}
			pause(20)
		}
		for i := len(syms) - 1; i >= 0; i-- {
			if err := c.key(syms[i], false); err != nil {
				return err
			}
			pause(20)
		}
	default:
		return fmt.Errorf("unknown command: %s", cmd)
	}
	return nil
}

type keyStep struct {
	sym  uint32
	down bool
	ms   int // pause after the event
}

// typeSteps presses and releases ch, inside Shift_L when ch needs Shift.
func typeSteps(ch rune) []keyStep {
	steps := []keyStep{{uint32(ch), true, 20}, {uint32(ch), false, 30}}
	if strings.ContainsRune(shifted, ch) {
		shift := keysyms["Shift_L"]
		steps = append([]keyStep{{shift, true, 20}}, append(steps, keyStep{shift, false, 20})...)
	}
	return steps
}

func combo(spec string) ([]uint32, error) {
	parts := []string{"+"}
	if spec != "+" {
		parts = strings.Split(spec, "+")
	}
	syms := make([]uint32, 0, len(parts))
	for _, p := range parts {
		s, err := keysym(p)
		if err != nil {
			return nil, err
		}
		syms = append(syms, s)
	}
	return syms, nil
}

func main() {
	if len(os.Args) < 5 {
		fmt.Fprintln(os.Stderr, "Usage: fennec-vm-vnc <screenshot|click|dclick|rclick|move|type|key> <host> <port> <pass> [args...]")
		os.Exit(2)
	}
	cmd, host, port, password := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	if cmd == "key" && len(os.Args) > 5 {
		// Refuse keys the server drops before connecting.
		if _, err := combo(os.Args[5]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	c, err := dial(host, port, password)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	err = run(c, cmd, os.Args[5:])
	c.conn.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
