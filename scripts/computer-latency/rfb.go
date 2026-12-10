package main

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"sync"
	"time"
)

// arrivals remembers when each received RFB byte range arrived, so a byte
// offset (the end of a rectangle) can be mapped to its arrival time.
type arrivals struct {
	mu    sync.Mutex
	ends  []int64
	times []time.Time
}

func (a *arrivals) add(end int64, at time.Time) {
	a.mu.Lock()
	a.ends = append(a.ends, end)
	a.times = append(a.times, at)
	a.mu.Unlock()
}

func (a *arrivals) at(offset int64) time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, end := range a.ends {
		if end >= offset {
			return a.times[i]
		}
	}
	return time.Time{}
}

// countingReader feeds RFB bytes from websocket messages and counts them.
type countingReader struct {
	next   func() ([]byte, time.Time, error)
	buffer []byte
	offset int64 // bytes consumed by the parser
	total  int64 // bytes received
	times  *arrivals
}

func (r *countingReader) Read(p []byte) (int, error) {
	for len(r.buffer) == 0 {
		data, at, err := r.next()
		if err != nil {
			return 0, err
		}
		r.total += int64(len(data))
		r.times.add(r.total, at)
		r.buffer = data
	}
	n := copy(p, r.buffer)
	r.buffer = r.buffer[n:]
	r.offset += int64(n)
	return n, nil
}

func (r *countingReader) ReadByte() (byte, error) {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	return b[0], nil
}

// feeder hands one zlib stream exactly the compressed bytes received so far,
// byte by byte, so the persistent inflater never reads past a rectangle.
type feeder struct{ data []byte }

func (f *feeder) Read(p []byte) (int, error) {
	if len(f.data) == 0 {
		return 0, errors.New("zlib stream starved")
	}
	n := copy(p, f.data)
	f.data = f.data[n:]
	return n, nil
}
func (f *feeder) ReadByte() (byte, error) {
	if len(f.data) == 0 {
		return 0, errors.New("zlib stream starved")
	}
	b := f.data[0]
	f.data = f.data[1:]
	return b, nil
}

type zstream struct {
	in     feeder
	reader io.ReadCloser
}

func (z *zstream) inflate(compressed []byte, size int) ([]byte, error) {
	z.in.data = append(z.in.data, compressed...)
	if z.reader == nil {
		reader, err := zlib.NewReader(&z.in)
		if err != nil {
			return nil, err
		}
		z.reader = reader
	}
	out := make([]byte, size)
	if _, err := io.ReadFull(z.reader, out); err != nil {
		return nil, err
	}
	return out, nil
}

// rfbClient is a measurement viewer that asks the server for exactly what the
// Desktop's noVNC 1.5 asks for (pixel format, encodings, quality and
// compression levels, fences and continuous updates), so the server sends the
// same kind of updates the Desktop gets.
type rfbClient struct {
	in            *countingReader
	send          func([]byte) error
	sent          int64
	width         int
	height        int
	pixels        []byte // RGBA
	streams       [4]zstream
	continuous    bool
	noContinuous  bool // experiment: keep request/response updates
	quality       int
	fineQuality   int
	compression   int
	updateStats   updateStats
	fullRequests  int
	deltaRequests int
	onRect        func(x, y, w, h int, end int64)
	onUpdate      func(start, end int64, bytes int64)
	sendMu        sync.Mutex
}

func (c *rfbClient) write(data []byte) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if err := c.send(data); err != nil {
		return err
	}
	c.sent += int64(len(data))
	return nil
}

// writeAt writes and returns the client byte offset after the message.
func (c *rfbClient) writeAt(data []byte) (int64, error) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if err := c.send(data); err != nil {
		return 0, err
	}
	c.sent += int64(len(data))
	return c.sent, nil
}

func (c *rfbClient) read(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(c.in, b)
	return b, err
}

func (c *rfbClient) handshake() error {
	version, err := c.read(12)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(version, []byte("RFB 003.")) {
		return fmt.Errorf("not an RFB server: %q", version)
	}
	if err := c.write([]byte("RFB 003.008\n")); err != nil {
		return err
	}
	count, err := c.read(1)
	if err != nil {
		return err
	}
	if count[0] == 0 {
		return errors.New("server refused the connection")
	}
	types, err := c.read(int(count[0]))
	if err != nil {
		return err
	}
	if !bytes.Contains(types, []byte{1}) {
		return fmt.Errorf("server needs authentication %v", types)
	}
	if err := c.write([]byte{1}); err != nil {
		return err
	}
	result, err := c.read(4)
	if err != nil || binary.BigEndian.Uint32(result) != 0 {
		return fmt.Errorf("security handshake failed: %v", err)
	}
	if err := c.write([]byte{1}); err != nil { // shared
		return err
	}
	init, err := c.read(24)
	if err != nil {
		return err
	}
	c.width, c.height = int(binary.BigEndian.Uint16(init[0:])), int(binary.BigEndian.Uint16(init[2:]))
	if _, err := c.read(int(binary.BigEndian.Uint32(init[20:]))); err != nil {
		return err
	}
	c.pixels = make([]byte, c.width*c.height*4)
	// noVNC: 32 bpp, depth 24, little endian, true colour, red shift 0.
	format := []byte{0, 0, 0, 0, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 0, 8, 16, 0, 0, 0}
	if err := c.write(format); err != nil {
		return err
	}
	encodings := []int32{
		1, // CopyRect
		7, // Tight
		0, // Raw
		-32 + int32(c.quality),
		-256 + int32(c.compression),
		-223, // DesktopSize
		-224, // LastRect
		-308, // ExtendedDesktopSize
		-312, // Fence
		-313, // ContinuousUpdates
		-307, // DesktopName
		-239, // Cursor
	}
	if c.fineQuality > 0 {
		encodings = append(encodings, -512+int32(c.fineQuality))
	}
	message := []byte{2, 0, 0, 0}
	binary.BigEndian.PutUint16(message[2:], uint16(len(encodings)))
	for _, encoding := range encodings {
		message = binary.BigEndian.AppendUint32(message, uint32(encoding))
	}
	if err := c.write(message); err != nil {
		return err
	}
	return c.requestUpdate(false)
}

func (c *rfbClient) requestUpdate(incremental bool) error {
	if incremental {
		c.deltaRequests++
	} else {
		c.fullRequests++
	}
	message := []byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if incremental {
		message[1] = 1
	}
	binary.BigEndian.PutUint16(message[6:], uint16(c.width))
	binary.BigEndian.PutUint16(message[8:], uint16(c.height))
	return c.write(message)
}

func (c *rfbClient) key(symbol uint32, down bool) (int64, error) {
	message := []byte{4, 0, 0, 0, 0, 0, 0, 0}
	if down {
		message[1] = 1
	}
	binary.BigEndian.PutUint32(message[4:], symbol)
	return c.writeAt(message)
}

func (c *rfbClient) pointer(x, y int, mask byte) (int64, error) {
	message := []byte{5, mask, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(message[2:], uint16(x))
	binary.BigEndian.PutUint16(message[4:], uint16(y))
	return c.writeAt(message)
}

func (c *rfbClient) pixel(x, y int) (r, g, b byte) {
	i := (y*c.width + x) * 4
	return c.pixels[i], c.pixels[i+1], c.pixels[i+2]
}

func (c *rfbClient) rgb(x, y int) [3]byte {
	r, g, b := c.pixel(x, y)
	return [3]byte{r, g, b}
}

// loop reads server messages until an error. The caller serializes access
// to the framebuffer through onRect, which runs on this goroutine.
func (c *rfbClient) loop() error {
	for {
		kind, err := c.in.ReadByte()
		if err != nil {
			return err
		}
		switch kind {
		case 0:
			if err := c.update(); err != nil {
				return err
			}
		case 1:
			header, err := c.read(5)
			if err != nil {
				return err
			}
			if _, err := c.read(6 * int(binary.BigEndian.Uint16(header[3:]))); err != nil {
				return err
			}
		case 2:
		case 3:
			header, err := c.read(7)
			if err != nil {
				return err
			}
			length := int32(binary.BigEndian.Uint32(header[3:]))
			if length < 0 {
				length = -length
			}
			if _, err := c.read(int(length)); err != nil {
				return err
			}
		case 150: // EndOfContinuousUpdates: enable them, as noVNC does.
			if !c.continuous && !c.noContinuous {
				c.continuous = true
				message := []byte{150, 1, 0, 0, 0, 0, 0, 0, 0, 0}
				binary.BigEndian.PutUint16(message[6:], uint16(c.width))
				binary.BigEndian.PutUint16(message[8:], uint16(c.height))
				if err := c.write(message); err != nil {
					return err
				}
			}
		case 248: // Fence: answer requests, as noVNC does.
			header, err := c.read(8)
			if err != nil {
				return err
			}
			flags := binary.BigEndian.Uint32(header[3:])
			payload, err := c.read(int(header[7]))
			if err != nil {
				return err
			}
			if flags&(1<<31) != 0 {
				reply := []byte{248, 0, 0, 0}
				reply = binary.BigEndian.AppendUint32(reply, flags&3) // noVNC echoes BlockBefore|BlockAfter only
				reply = append(reply, byte(len(payload)))
				reply = append(reply, payload...)
				if err := c.write(reply); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("unsupported server message %d", kind)
		}
	}
}

func (c *rfbClient) update() error {
	start := c.in.offset - 1
	c.updateStats = updateStats{Started: time.Now()}
	header, err := c.read(3)
	if err != nil {
		return err
	}
	count := int(binary.BigEndian.Uint16(header[1:]))
	for i := 0; count == 0xffff || i < count; i++ {
		rect, err := c.read(12)
		if err != nil {
			return err
		}
		x, y := int(binary.BigEndian.Uint16(rect[0:])), int(binary.BigEndian.Uint16(rect[2:]))
		w, h := int(binary.BigEndian.Uint16(rect[4:])), int(binary.BigEndian.Uint16(rect[6:]))
		encoding := int32(binary.BigEndian.Uint32(rect[8:]))
		if encoding == -224 {
			break
		}
		before := c.in.offset
		if err := c.rect(x, y, w, h, encoding); err != nil {
			return fmt.Errorf("encoding %d: %w", encoding, err)
		}
		if encoding >= 0 {
			c.updateStats.Rectangles++
			c.updateStats.Pixels += w * h
			if encoding == 7 {
				c.updateStats.TightBytes += c.in.offset - before + 12
			} else {
				c.updateStats.OtherBytes += c.in.offset - before + 12
			}
		}
		if encoding >= 0 && c.onRect != nil {
			c.onRect(x, y, w, h, c.in.offset)
		}
	}
	if c.onUpdate != nil {
		c.onUpdate(start, c.in.offset, c.in.offset-start)
	}
	if !c.continuous {
		return c.requestUpdate(true)
	}
	return nil
}

func (c *rfbClient) resize(w, h int) {
	c.width, c.height = w, h
	c.pixels = make([]byte, w*h*4)
}

func (c *rfbClient) rect(x, y, w, h int, encoding int32) error {
	switch encoding {
	case 0:
		data, err := c.read(w * h * 4)
		if err != nil {
			return err
		}
		for row := 0; row < h; row++ {
			copy(c.pixels[((y+row)*c.width+x)*4:], data[row*w*4:(row+1)*w*4])
		}
		return nil
	case 1:
		source, err := c.read(4)
		if err != nil {
			return err
		}
		sx, sy := int(binary.BigEndian.Uint16(source[0:])), int(binary.BigEndian.Uint16(source[2:]))
		copied := make([]byte, w*h*4)
		for row := 0; row < h; row++ {
			copy(copied[row*w*4:], c.pixels[((sy+row)*c.width+sx)*4:((sy+row)*c.width+sx+w)*4])
		}
		for row := 0; row < h; row++ {
			copy(c.pixels[((y+row)*c.width+x)*4:], copied[row*w*4:(row+1)*w*4])
		}
		return nil
	case 7:
		return c.tight(x, y, w, h)
	case -223:
		c.resize(w, h)
		return nil
	case -308:
		header, err := c.read(4)
		if err != nil {
			return err
		}
		if _, err := c.read(16 * int(header[0])); err != nil {
			return err
		}
		c.resize(w, h)
		return nil
	case -307:
		length, err := c.read(4)
		if err != nil {
			return err
		}
		_, err = c.read(int(binary.BigEndian.Uint32(length)))
		return err
	case -239:
		_, err := c.read(w*h*4 + (w+7)/8*h)
		return err
	}
	return errors.New("unexpected encoding")
}

func (c *rfbClient) compactLength() (int, error) {
	length := 0
	for i := 0; i < 3; i++ {
		b, err := c.in.ReadByte()
		if err != nil {
			return 0, err
		}
		if i == 2 {
			length |= int(b) << 14
			break
		}
		length |= int(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			break
		}
	}
	return length, nil
}

func (c *rfbClient) fill(x, y, w, h int, r, g, b byte) {
	for row := y; row < y+h; row++ {
		for col := x; col < x+w; col++ {
			i := (row*c.width + col) * 4
			c.pixels[i], c.pixels[i+1], c.pixels[i+2], c.pixels[i+3] = r, g, b, 255
		}
	}
}

func (c *rfbClient) tight(x, y, w, h int) error {
	control, err := c.in.ReadByte()
	if err != nil {
		return err
	}
	for i := 0; i < 4; i++ {
		if control&(1<<i) != 0 && c.streams[i].reader != nil {
			c.streams[i].reader.Close()
			c.streams[i] = zstream{}
		}
	}
	kind := control >> 4
	switch {
	case kind == 8:
		pixel, err := c.read(3)
		if err != nil {
			return err
		}
		c.fill(x, y, w, h, pixel[0], pixel[1], pixel[2])
		return nil
	case kind == 9:
		length, err := c.compactLength()
		if err != nil {
			return err
		}
		data, err := c.read(length)
		if err != nil {
			return err
		}
		c.updateStats.JPEGBytes += length
		picture, err := jpeg.Decode(bufio.NewReader(bytes.NewReader(data)))
		if err != nil {
			return err
		}
		bounds := picture.Bounds()
		rgba, ok := picture.(*image.YCbCr)
		for row := 0; row < h && row < bounds.Dy(); row++ {
			for col := 0; col < w && col < bounds.Dx(); col++ {
				var r, g, b uint32
				if ok {
					r, g, b, _ = rgba.At(bounds.Min.X+col, bounds.Min.Y+row).RGBA()
				} else {
					r, g, b, _ = picture.At(bounds.Min.X+col, bounds.Min.Y+row).RGBA()
				}
				i := ((y+row)*c.width + x + col) * 4
				c.pixels[i], c.pixels[i+1], c.pixels[i+2], c.pixels[i+3] = byte(r>>8), byte(g>>8), byte(b>>8), 255
			}
		}
		return nil
	case kind&8 != 0:
		return fmt.Errorf("unsupported tight compression %x", control)
	}
	stream := int(kind & 3)
	filter := byte(0)
	if kind&4 != 0 {
		if filter, err = c.in.ReadByte(); err != nil {
			return err
		}
	}
	var palette [][3]byte
	bits := 24
	switch filter {
	case 0:
	case 1:
		count, err := c.in.ReadByte()
		if err != nil {
			return err
		}
		colors, err := c.read(3 * (int(count) + 1))
		if err != nil {
			return err
		}
		for i := 0; i <= int(count); i++ {
			palette = append(palette, [3]byte{colors[3*i], colors[3*i+1], colors[3*i+2]})
		}
		bits = 8
		if len(palette) == 2 {
			bits = 1
		}
	default:
		return fmt.Errorf("unsupported tight filter %d", filter)
	}
	rowBytes := w * 3
	if bits == 8 {
		rowBytes = w
	} else if bits == 1 {
		rowBytes = (w + 7) / 8
	}
	size := rowBytes * h
	var data []byte
	if size < 12 {
		if data, err = c.read(size); err != nil {
			return err
		}
	} else {
		length, err := c.compactLength()
		if err != nil {
			return err
		}
		compressed, err := c.read(length)
		if err != nil {
			return err
		}
		if data, err = c.streams[stream].inflate(compressed, size); err != nil {
			return err
		}
	}
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			var p [3]byte
			switch bits {
			case 24:
				copy(p[:], data[row*rowBytes+col*3:])
			case 8:
				p = palette[int(data[row*rowBytes+col])%len(palette)]
			case 1:
				p = palette[(data[row*rowBytes+col/8]>>(7-col%8))&1]
			}
			i := ((y+row)*c.width + x + col) * 4
			c.pixels[i], c.pixels[i+1], c.pixels[i+2], c.pixels[i+3] = p[0], p[1], p[2], 255
		}
	}
	return nil
}
