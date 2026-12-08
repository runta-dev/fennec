package computer

import "encoding/binary"

// inputScanner follows the viewer → VNC server byte stream of one RFB
// connection (protocol 3.8, security type None, as Xtigervnc is started here)
// and reports whether a chunk carried keyboard, pointer or clipboard input. View-only
// viewers (the read-only preview in a message) send no input at all.
//
// It never changes the stream. On anything it does not understand it stops
// scanning for the rest of the connection and reports no input.
type inputScanner struct {
	handshake int // bytes of the client handshake still to skip
	pending   []byte
	broken    bool
}

func newInputScanner() *inputScanner {
	// "RFB 003.008\n", the chosen security type, ClientInit's shared flag.
	return &inputScanner{handshake: 12 + 1 + 1}
}

// feed consumes the next chunk and reports whether it contained a key,
// pointer or clipboard event.
func (s *inputScanner) feed(data []byte) bool {
	if s.broken {
		return false
	}
	if s.handshake > 0 {
		skip := min(s.handshake, len(data))
		s.handshake -= skip
		data = data[skip:]
	}
	s.pending = append(s.pending, data...)
	input := false
	for len(s.pending) > 0 {
		size, isInput, known := clientMessageSize(s.pending)
		if !known {
			s.broken, s.pending = true, nil
			return input
		}
		if size == 0 || size > len(s.pending) {
			break // need more bytes
		}
		input = input || isInput
		s.pending = s.pending[size:]
	}
	if len(s.pending) == 0 {
		s.pending = nil
	}
	return input
}

// clientMessageSize returns the full size of the client message at the start
// of b (0 when more bytes are needed to tell) and whether it is user input.
func clientMessageSize(b []byte) (size int, input, known bool) {
	need := func(n int) bool { return len(b) >= n }
	switch b[0] {
	case 0: // SetPixelFormat
		return 20, false, true
	case 2: // SetEncodings
		if !need(4) {
			return 0, false, true
		}
		return 4 + 4*int(binary.BigEndian.Uint16(b[2:])), false, true
	case 3: // FramebufferUpdateRequest
		return 10, false, true
	case 4: // KeyEvent
		return 8, true, true
	case 5: // PointerEvent
		return 6, true, true
	case 6: // ClientCutText; a negative length is the extended clipboard
		if !need(8) {
			return 0, false, true
		}
		length := int32(binary.BigEndian.Uint32(b[4:]))
		if length < 0 {
			length = -length
		}
		return 8 + int(length), true, true
	case 150: // EnableContinuousUpdates
		return 10, false, true
	case 248: // ClientFence
		if !need(9) {
			return 0, false, true
		}
		return 9 + int(b[8]), false, true
	case 250: // XVP client message
		return 4, false, true
	case 251: // SetDesktopSize
		if !need(8) {
			return 0, false, true
		}
		return 8 + 16*int(b[6]), false, true
	case 255: // QEMU client message; subtype 0 is the extended key event
		if !need(2) {
			return 0, false, true
		}
		if b[1] == 0 {
			return 12, true, true
		}
	}
	return 0, false, false
}
