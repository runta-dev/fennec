package computer

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// streamTrace records when RFB bytes pass the service, for latency
// measurements (scripts/computer-latency). It is off unless
// FENNEC_COMPUTER_TRACE names a file when the service starts. Each line is
// "<unix ns> <stream> <direction> <end offset>": "up" bytes from the viewer
// written to the VNC server, "vnc" bytes read from the VNC server and "ws"
// bytes handed on towards the viewer. Offsets count RFB bytes per direction,
// so a viewer that counts the same bytes can join its own timestamps to them.
type streamTrace struct {
	mu     sync.Mutex
	file   *os.File
	serial atomic.Uint64
}

func openStreamTrace() *streamTrace {
	path := os.Getenv("FENNEC_COMPUTER_TRACE")
	if path == "" {
		return nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil
	}
	return &streamTrace{file: file}
}

func (trace *streamTrace) stream() uint64 {
	if trace == nil {
		return 0
	}
	return trace.serial.Add(1)
}

func (trace *streamTrace) mark(stream uint64, direction string, offset int64) {
	if trace == nil {
		return
	}
	line := fmt.Sprintf("%d %d %s %d\n", time.Now().UnixNano(), stream, direction, offset)
	trace.mu.Lock()
	trace.file.WriteString(line)
	trace.mu.Unlock()
}
