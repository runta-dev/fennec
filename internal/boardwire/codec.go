package boardwire

import (
	"bytes"
	"io"
	"sync"

	"github.com/andybalholm/brotli"
)

var prefix = []byte("FENNEC-BR1\n")
var encoders = sync.Pool{New: func() any { return brotli.NewWriterLevel(io.Discard, 6) }}

func Encode(data []byte) []byte {
	if len(data) < 1024 {
		return data
	}
	var output bytes.Buffer
	output.Write(prefix)
	writer := encoders.Get().(*brotli.Writer)
	writer.Reset(&output)
	_, _ = writer.Write(data)
	_ = writer.Close()
	writer.Reset(io.Discard)
	encoders.Put(writer)
	if output.Len() >= len(data) {
		return data
	}
	return output.Bytes()
}

func Decode(data []byte) ([]byte, error) {
	if !bytes.HasPrefix(data, prefix) {
		return data, nil
	}
	return io.ReadAll(brotli.NewReader(bytes.NewReader(data[len(prefix):])))
}
