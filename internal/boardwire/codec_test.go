package boardwire

import (
	"bytes"
	"sync"
	"testing"
)

func TestRoundTripAndLegacyResponse(t *testing.T) {
	for _, data := range [][]byte{[]byte(`{"ok":true}`), bytes.Repeat([]byte(`{"body":"A complete message, including links and attachments","id":123}`), 1000)} {
		encoded := Encode(data)
		decoded, err := Decode(encoded)
		if err != nil || !bytes.Equal(data, decoded) {
			t.Fatal("round trip", err)
		}
		legacy, err := Decode(data)
		if err != nil || !bytes.Equal(data, legacy) {
			t.Fatal("legacy response", err)
		}
		if len(data) > 1024 && len(encoded) >= len(data)/10 {
			t.Fatal("large response was not compressed")
		}
	}
	if _, err := Decode(append(append([]byte(nil), prefix...), 255)); err == nil {
		t.Fatal("corrupt frame accepted")
	}
}

func TestConcurrentCompression(t *testing.T) {
	var workers sync.WaitGroup
	for index := range 20 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			data := bytes.Repeat([]byte{byte(index), 12, 42, 97}, 4096)
			decoded, err := Decode(Encode(data))
			if err != nil || !bytes.Equal(decoded, data) {
				t.Error("concurrent round trip", err)
			}
		}()
	}
	workers.Wait()
}
