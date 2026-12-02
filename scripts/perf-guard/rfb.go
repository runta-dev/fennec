package main

import (
	"crypto/des"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"math/bits"
	"net"
	"time"
)

type framebuffer struct {
	net.Conn
	pixels *image.RGBA
}

func connectFramebuffer(address, password string) (*framebuffer, error) {
	connection, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		return nil, err
	}
	client := &framebuffer{Conn: connection}
	if err := client.initialize(password); err != nil {
		connection.Close()
		return nil, err
	}
	return client, nil
}

func (client *framebuffer) read(size int) ([]byte, error) {
	data := make([]byte, size)
	_, err := io.ReadFull(client.Conn, data)
	return data, err
}

func (client *framebuffer) initialize(password string) error {
	client.SetDeadline(time.Now().Add(10 * time.Second))
	version, err := client.read(12)
	if err != nil {
		return err
	}
	if string(version) != "RFB 003.008\n" {
		return fmt.Errorf("unsupported RFB version %q", version)
	}
	if _, err := client.Write(version); err != nil {
		return err
	}
	count, err := client.read(1)
	if err != nil {
		return err
	}
	types, err := client.read(int(count[0]))
	if err != nil {
		return err
	}
	found := false
	for _, security := range types {
		found = found || security == 2
	}
	if !found {
		return fmt.Errorf("VNC authentication unavailable")
	}
	if _, err := client.Write([]byte{2}); err != nil {
		return err
	}
	challenge, err := client.read(16)
	if err != nil {
		return err
	}
	key := make([]byte, 8)
	copy(key, password)
	for index := range key {
		key[index] = bits.Reverse8(key[index])
	}
	cipher, err := des.NewCipher(key)
	if err != nil {
		return err
	}
	response := make([]byte, 16)
	cipher.Encrypt(response[:8], challenge[:8])
	cipher.Encrypt(response[8:], challenge[8:])
	if _, err := client.Write(response); err != nil {
		return err
	}
	status, err := client.read(4)
	if err != nil {
		return err
	}
	if binary.BigEndian.Uint32(status) != 0 {
		return fmt.Errorf("VNC authentication failed")
	}
	if _, err := client.Write([]byte{1}); err != nil {
		return err
	}
	init, err := client.read(24)
	if err != nil {
		return err
	}
	width, height := int(binary.BigEndian.Uint16(init)), int(binary.BigEndian.Uint16(init[2:]))
	if width < 1 || height < 1 || width > 4096 || height > 4096 {
		return fmt.Errorf("invalid framebuffer dimensions")
	}
	nameLength := binary.BigEndian.Uint32(init[20:])
	if nameLength > 4096 {
		return fmt.Errorf("invalid framebuffer name length")
	}
	if _, err := client.read(int(nameLength)); err != nil {
		return err
	}
	client.pixels = image.NewRGBA(image.Rect(0, 0, width, height))
	format := []byte{0, 0, 0, 0, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 0, 8, 16, 0, 0, 0}
	if _, err := client.Write(format); err != nil {
		return err
	}
	encodings := []byte{2, 0, 0, 3, 0, 0, 0, 0, 255, 255, 255, 33, 255, 255, 254, 204}
	_, err = client.Write(encodings)
	return err
}

func (client *framebuffer) key(symbol uint32) error {
	message := []byte{4, 1, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(message[4:], symbol)
	binary.BigEndian.PutUint32(message[12:], symbol)
	_, err := client.Write(message)
	return err
}

func (client *framebuffer) capture(region image.Rectangle) (*image.RGBA, error) {
	client.SetDeadline(time.Now().Add(3 * time.Second))
	if region.Empty() || !region.In(client.pixels.Bounds()) {
		return nil, fmt.Errorf("invalid capture region %v for display %v", region, client.pixels.Bounds())
	}
	request := []byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(request[2:], uint16(region.Min.X))
	binary.BigEndian.PutUint16(request[4:], uint16(region.Min.Y))
	binary.BigEndian.PutUint16(request[6:], uint16(region.Dx()))
	binary.BigEndian.PutUint16(request[8:], uint16(region.Dy()))
	if _, err := client.Write(request); err != nil {
		return nil, err
	}
	for messages := 0; messages < 32; messages++ {
		kind, err := client.read(1)
		if err != nil {
			return nil, err
		}
		switch kind[0] {
		case 0:
			header, err := client.read(3)
			if err != nil {
				return nil, err
			}
			painted := false
			for rectangles := int(binary.BigEndian.Uint16(header[1:])); rectangles > 0; rectangles-- {
				header, err := client.read(12)
				if err != nil {
					return nil, err
				}
				left, top := int(binary.BigEndian.Uint16(header)), int(binary.BigEndian.Uint16(header[2:]))
				width, height := int(binary.BigEndian.Uint16(header[4:])), int(binary.BigEndian.Uint16(header[6:]))
				encoding := int32(binary.BigEndian.Uint32(header[8:]))
				switch encoding {
				case 0:
					bounds := image.Rect(left, top, left+width, top+height)
					if !bounds.In(client.pixels.Bounds()) {
						return nil, fmt.Errorf("frame rectangle outside display")
					}
					for row := top; row < top+height; row++ {
						start := client.pixels.PixOffset(left, row)
						if _, err := io.ReadFull(client.Conn, client.pixels.Pix[start:start+width*4]); err != nil {
							return nil, err
						}
					}
					painted = true
				case -223, -308:
					if width != client.pixels.Rect.Dx() || height != client.pixels.Rect.Dy() {
						return nil, fmt.Errorf("display resized during measurement")
					}
					if encoding == -308 {
						screens, err := client.read(4)
						if err != nil {
							return nil, err
						}
						if _, err := client.read(int(screens[0]) * 16); err != nil {
							return nil, err
						}
					}
				default:
					return nil, fmt.Errorf("unsupported frame encoding %d", encoding)
				}
			}
			if painted {
				result := image.NewRGBA(region)
				for row := region.Min.Y; row < region.Max.Y; row++ {
					start := client.pixels.PixOffset(region.Min.X, row)
					copy(result.Pix[result.PixOffset(region.Min.X, row):], client.pixels.Pix[start:start+region.Dx()*4])
				}
				for offset := 3; offset < len(result.Pix); offset += 4 {
					result.Pix[offset] = 255
				}
				return result, nil
			}
			if _, err := client.Write(request); err != nil {
				return nil, err
			}
		case 2:
		case 3:
			header, err := client.read(7)
			if err != nil {
				return nil, err
			}
			length := binary.BigEndian.Uint32(header[3:])
			if length > 1<<20 {
				return nil, fmt.Errorf("clipboard too large")
			}
			if _, err := io.CopyN(io.Discard, client.Conn, int64(length)); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unsupported server message %d", kind[0])
		}
	}
	return nil, fmt.Errorf("no framebuffer pixels")
}
