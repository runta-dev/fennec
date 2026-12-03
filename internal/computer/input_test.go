package computer

import (
	"encoding/binary"
	"testing"
)

func clientHandshake() []byte { return append([]byte("RFB 003.008\n"), 1, 1) }

func TestInputScannerFindsKeysAndPointerOnly(t *testing.T) {
	scanner := newInputScanner()
	encodings := []byte{2, 0, 0, 2, 0, 0, 0, 7, 0xff, 0xff, 0xfe, 0xc7}
	request := []byte{3, 1, 0, 0, 0, 0, 5, 0, 2, 208}
	fence := []byte{248, 0, 0, 0, 0, 0, 0, 3, 2, 9, 9}
	if scanner.feed(append(clientHandshake(), append(append(append([]byte{0}, make([]byte, 19)...), encodings...), request...)...)) {
		t.Fatal("setup messages are not input")
	}
	if scanner.feed(fence) {
		t.Fatal("a fence reply is not input")
	}
	if !scanner.feed([]byte{4, 1, 0, 0, 0, 0, 0, 0x61}) {
		t.Fatal("key event not seen")
	}
	if !scanner.feed([]byte{5, 1, 0, 10, 0, 20}) {
		t.Fatal("pointer event not seen")
	}
	qemu := []byte{255, 0, 0, 1, 0, 0, 0, 0x61, 0, 0, 0, 0x1e}
	if !scanner.feed(qemu) {
		t.Fatal("noVNC's extended key event not seen")
	}
}

func TestInputScannerJoinsSplitMessages(t *testing.T) {
	scanner := newInputScanner()
	cut := make([]byte, 8)
	cut[0] = 6 // ClientCutText
	binary.BigEndian.PutUint32(cut[4:], 5)
	stream := append(clientHandshake(), append(append(cut, []byte("hello")...), 4, 1, 0, 0, 0, 0, 0, 0x62)...)
	seen := false
	for _, b := range stream {
		seen = scanner.feed([]byte{b}) || seen
	}
	if !seen || scanner.broken {
		t.Fatalf("seen=%v broken=%v", seen, scanner.broken)
	}
}

func TestInputScannerStopsOnUnknownMessages(t *testing.T) {
	scanner := newInputScanner()
	if scanner.feed(append(clientHandshake(), 77, 4, 1, 0, 0, 0, 0, 0, 0x61)) || !scanner.broken {
		t.Fatal("unknown message should stop scanning without reporting input")
	}
	if scanner.feed([]byte{4, 1, 0, 0, 0, 0, 0, 0x61}) {
		t.Fatal("a broken scanner reports nothing")
	}
}
