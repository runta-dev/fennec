package computer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"strings"
	"time"
)

// rfbClient is a minimal, zero-dependency RFB 3.8 client over the local
// TigerVNC Unix socket so agents can capture screenshots and send mouse/key
// input to any X11 desktop window without external xdotool/scrot binaries.
type rfbClient struct {
	conn   net.Conn
	br     *bufio.Reader
	width  int
	height int
}

func dialRFB(ctx context.Context, vncSock string) (*rfbClient, error) {
	if vncSock == "" {
		return nil, errors.New("vnc socket path is unavailable")
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", vncSock)
	if err != nil {
		return nil, err
	}
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	br := bufio.NewReaderSize(conn, 64<<10)

	ver := make([]byte, 12)
	if _, err := io.ReadFull(br, ver); err != nil {
		conn.Close()
		return nil, err
	}
	if _, err := conn.Write([]byte("RFB 003.008\n")); err != nil {
		conn.Close()
		return nil, err
	}
	nSec, err := br.ReadByte()
	if err != nil || nSec == 0 {
		conn.Close()
		return nil, fmt.Errorf("rfb security negotiation failed: %v", err)
	}
	secTypes := make([]byte, nSec)
	if _, err := io.ReadFull(br, secTypes); err != nil {
		conn.Close()
		return nil, err
	}
	// SecurityType 1 = None (local mode-0600 Unix socket).
	if _, err := conn.Write([]byte{1}); err != nil {
		conn.Close()
		return nil, err
	}
	var secResult uint32
	if err := binary.Read(br, binary.BigEndian, &secResult); err != nil || secResult != 0 {
		conn.Close()
		return nil, fmt.Errorf("rfb auth rejected (%d): %v", secResult, err)
	}
	// ClientInit: shared=1.
	if _, err := conn.Write([]byte{1}); err != nil {
		conn.Close()
		return nil, err
	}
	initHdr := make([]byte, 24)
	if _, err := io.ReadFull(br, initHdr); err != nil {
		conn.Close()
		return nil, err
	}
	w := int(binary.BigEndian.Uint16(initHdr[0:2]))
	h := int(binary.BigEndian.Uint16(initHdr[2:4]))
	nameLen := binary.BigEndian.Uint32(initHdr[20:24])
	if _, err := io.CopyN(io.Discard, br, int64(nameLen)); err != nil {
		conn.Close()
		return nil, err
	}
	// SetPixelFormat: 32bpp, 24 depth, little-endian, true-color, R=16, G=8, B=0 (BGRA).
	pf := make([]byte, 20)
	pf[0] = 0 // SetPixelFormat
	pf[4] = 32
	pf[5] = 24
	pf[6] = 0 // little-endian
	pf[7] = 1 // true-color
	binary.BigEndian.PutUint16(pf[8:10], 255)
	binary.BigEndian.PutUint16(pf[10:12], 255)
	binary.BigEndian.PutUint16(pf[12:14], 255)
	pf[14] = 16 // red shift
	pf[15] = 8  // green shift
	pf[16] = 0  // blue shift
	if _, err := conn.Write(pf); err != nil {
		conn.Close()
		return nil, err
	}
	// SetEncodings: Raw (0).
	if _, err := conn.Write([]byte{2, 0, 0, 1, 0, 0, 0, 0}); err != nil {
		conn.Close()
		return nil, err
	}
	return &rfbClient{conn: conn, br: br, width: w, height: h}, nil
}

func (r *rfbClient) Close() error {
	return r.conn.Close()
}

// probeRFB verifies that the local TigerVNC Unix socket accepts a full RFB 3.8
// SecurityType None handshake. Unlike a bare dial-and-close (which TigerVNC
// counts as an unauthenticated security failure and eventually blacklists),
// completing the None handshake leaves the server's failure count clean and
// detects an already-blacklisted Xtigervnc ("Too many security failures").
func probeRFB(ctx context.Context, vncSock string) error {
	if vncSock == "" {
		return errors.New("vnc socket path is unavailable")
	}
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", vncSock)
	if err != nil {
		return err
	}
	defer conn.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	} else {
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	}
	br := bufio.NewReaderSize(conn, 256)
	ver := make([]byte, 12)
	if _, err := io.ReadFull(br, ver); err != nil {
		return err
	}
	if !bytes.HasPrefix(ver, []byte("RFB ")) {
		return fmt.Errorf("unexpected rfb banner: %q", ver)
	}
	if _, err := conn.Write([]byte("RFB 003.008\n")); err != nil {
		return err
	}
	nSec, err := br.ReadByte()
	if err != nil {
		return err
	}
	if nSec == 0 {
		return errors.New("rfb security negotiation rejected")
	}
	secTypes := make([]byte, nSec)
	if _, err := io.ReadFull(br, secTypes); err != nil {
		return err
	}
	if !bytes.Contains(secTypes, []byte{1}) {
		return errors.New("rfb server does not offer security type None")
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		return err
	}
	var secResult uint32
	if err := binary.Read(br, binary.BigEndian, &secResult); err != nil {
		return err
	}
	if secResult != 0 {
		return fmt.Errorf("rfb auth rejected (%d)", secResult)
	}
	// Send ClientInit (shared=1) and read ServerInit header so Xtigervnc
	// transitions to RFBSTATE_NORMAL cleanly before we close.
	if _, err := conn.Write([]byte{1}); err != nil {
		return err
	}
	initHdr := make([]byte, 24)
	if _, err := io.ReadFull(br, initHdr); err != nil {
		return err
	}
	return nil
}

// DesktopScreenshot captures the full cloud desktop framebuffer over RFB and
// encodes it as JPEG (default) or PNG.
func DesktopScreenshot(ctx context.Context, vncSock, format string, quality int) ([]byte, int, int, error) {
	c, err := dialRFB(ctx, vncSock)
	if err != nil {
		return nil, 0, 0, err
	}
	defer c.Close()

	req := make([]byte, 10)
	req[0] = 3 // FramebufferUpdateRequest
	req[1] = 0 // non-incremental
	binary.BigEndian.PutUint16(req[6:8], uint16(c.width))
	binary.BigEndian.PutUint16(req[8:10], uint16(c.height))
	if _, err := c.conn.Write(req); err != nil {
		return nil, 0, 0, err
	}

	img := image.NewRGBA(image.Rect(0, 0, c.width, c.height))
	for {
		msgType, err := c.br.ReadByte()
		if err != nil {
			return nil, 0, 0, err
		}
		if msgType != 0 {
			return nil, 0, 0, fmt.Errorf("unexpected rfb message type %d", msgType)
		}
		if _, err := c.br.ReadByte(); err != nil {
			return nil, 0, 0, err
		}
		var nRects uint16
		if err := binary.Read(c.br, binary.BigEndian, &nRects); err != nil {
			return nil, 0, 0, err
		}
		rowBuf := make([]byte, c.width*4)
		for i := 0; i < int(nRects); i++ {
			rh := make([]byte, 12)
			if _, err := io.ReadFull(c.br, rh); err != nil {
				return nil, 0, 0, err
			}
			rx := int(binary.BigEndian.Uint16(rh[0:2]))
			ry := int(binary.BigEndian.Uint16(rh[2:4]))
			rw := int(binary.BigEndian.Uint16(rh[4:6]))
			rht := int(binary.BigEndian.Uint16(rh[6:8]))
			rowBytes := rw * 4
			if len(rowBuf) < rowBytes {
				rowBuf = make([]byte, rowBytes)
			}
			for y := 0; y < rht; y++ {
				if _, err := io.ReadFull(c.br, rowBuf[:rowBytes]); err != nil {
					return nil, 0, 0, err
				}
				dstOff := (ry+y)*img.Stride + rx*4
				for x := 0; x < rw; x++ {
					s := x * 4
					d := dstOff + x*4
					// BGRA -> RGBA
					img.Pix[d] = rowBuf[s+2]
					img.Pix[d+1] = rowBuf[s+1]
					img.Pix[d+2] = rowBuf[s]
					img.Pix[d+3] = 255
				}
			}
		}
		break
	}

	var out bytes.Buffer
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "png":
		if err := png.Encode(&out, img); err != nil {
			return nil, 0, 0, err
		}
	default:
		if quality <= 0 || quality > 100 {
			quality = 75
		}
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}); err != nil {
			return nil, 0, 0, err
		}
	}
	return out.Bytes(), c.width, c.height, nil
}

// DesktopClick sends a pointer click at framebuffer coordinates (x, y).
func DesktopClick(ctx context.Context, vncSock string, x, y int, button string) error {
	c, err := dialRFB(ctx, vncSock)
	if err != nil {
		return err
	}
	defer c.Close()

	var mask byte = 1 // left
	switch strings.ToLower(button) {
	case "middle":
		mask = 2
	case "right":
		mask = 4
	}
	send := func(m byte) error {
		pkt := make([]byte, 6)
		pkt[0] = 5 // PointerEvent
		pkt[1] = m
		binary.BigEndian.PutUint16(pkt[2:4], uint16(x))
		binary.BigEndian.PutUint16(pkt[4:6], uint16(y))
		_, err := c.conn.Write(pkt)
		return err
	}
	if err := send(0); err != nil {
		return err
	}
	if err := send(mask); err != nil {
		return err
	}
	return send(0)
}

func sendRFBKey(conn net.Conn, down bool, keysym uint32) error {
	pkt := make([]byte, 8)
	pkt[0] = 4 // KeyEvent
	if down {
		pkt[1] = 1
	}
	binary.BigEndian.PutUint32(pkt[4:8], keysym)
	_, err := conn.Write(pkt)
	return err
}

func rfbKeySym(name string) (uint32, bool) {
	switch name {
	case "Enter", "Return":
		return 0xff0d, true
	case "Escape", "Esc":
		return 0xff1b, true
	case "Tab":
		return 0xff09, true
	case "Backspace", "BackSpace":
		return 0xff08, true
	case "Delete":
		return 0xffff, true
	case "ArrowLeft", "Left":
		return 0xff51, true
	case "ArrowUp", "Up":
		return 0xff52, true
	case "ArrowRight", "Right":
		return 0xff53, true
	case "ArrowDown", "Down":
		return 0xff54, true
	case "Control", "Ctrl":
		return 0xffe3, true
	case "Alt":
		return 0xffe9, true
	case "Shift":
		return 0xffe1, true
	case "Space":
		return 0x0020, true
	}
	if len(name) == 1 && name[0] >= 0x20 && name[0] <= 0x7e {
		return uint32(name[0]), true
	}
	return 0, false
}

// DesktopKey sends a single key or modifier combo (e.g. "Enter", "Control+l")
// over RFB to the cloud desktop.
func DesktopKey(ctx context.Context, vncSock, combo string) error {
	c, err := dialRFB(ctx, vncSock)
	if err != nil {
		return err
	}
	defer c.Close()

	parts := strings.Split(combo, "+")
	syms := make([]uint32, 0, len(parts))
	for _, p := range parts {
		sym, ok := rfbKeySym(strings.TrimSpace(p))
		if !ok {
			return fmt.Errorf("unsupported desktop key %q", p)
		}
		syms = append(syms, sym)
	}
	for _, sym := range syms {
		if err := sendRFBKey(c.conn, true, sym); err != nil {
			return err
		}
	}
	for i := len(syms) - 1; i >= 0; i-- {
		if err := sendRFBKey(c.conn, false, syms[i]); err != nil {
			return err
		}
	}
	return nil
}

// DesktopType types an ASCII string into the focused desktop window over RFB.
func DesktopType(ctx context.Context, vncSock, text string) error {
	c, err := dialRFB(ctx, vncSock)
	if err != nil {
		return err
	}
	defer c.Close()

	for _, r := range text {
		var sym uint32
		switch r {
		case '\n', '\r':
			sym = 0xff0d
		case '\t':
			sym = 0xff09
		default:
			if r < 0x20 || r > 0x7e {
				continue
			}
			sym = uint32(r)
		}
		if err := sendRFBKey(c.conn, true, sym); err != nil {
			return err
		}
		if err := sendRFBKey(c.conn, false, sym); err != nil {
			return err
		}
	}
	return nil
}
