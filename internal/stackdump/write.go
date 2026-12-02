package stackdump

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"sync"
	"time"
)

const maxDump = 64 << 20

// Write saves all goroutine stacks to a new file in dir and returns its path.
func Write(dir string) (string, error) {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) || len(buf) >= maxDump {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("goroutines-%d-%s.txt", os.Getpid(), time.Now().UTC().Format("20060102T150405.000")))
	return path, os.WriteFile(path, buf, 0o600)
}

// ProfileLength is how long a CPU profile started by a signal runs.
var ProfileLength = 60 * time.Second

// TraceLength is how long the execution trace taken with a signal's CPU
// profile runs: it shows what wakes the process (timers, I/O, channels),
// which a CPU profile can't (FEN-468).
var TraceLength = 10 * time.Second

type cpuProfile struct {
	file      *os.File
	trace     *os.File
	traceStop *time.Timer
	mu        sync.Mutex
}

// startCPUProfile writes a CPU profile to a new file in dir until stop.
func startCPUProfile(dir string) (*cpuProfile, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, fmt.Sprintf("cpu-%d-%s.pprof", os.Getpid(), time.Now().UTC().Format("20060102T150405.000")))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	p := &cpuProfile{file: f}
	tracePath := filepath.Join(dir, fmt.Sprintf("trace-%d-%s.trace", os.Getpid(), time.Now().UTC().Format("20060102T150405.000")))
	if tf, err := os.OpenFile(tracePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
		if trace.Start(tf) == nil {
			p.trace = tf
			p.traceStop = time.AfterFunc(TraceLength, p.stopTrace)
		} else {
			tf.Close()
			os.Remove(tracePath)
		}
	}
	return p, nil
}

func (p *cpuProfile) stopTrace() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.trace != nil {
		trace.Stop()
		p.trace.Close()
		p.trace = nil
	}
}

func (p *cpuProfile) stop() {
	pprof.StopCPUProfile()
	p.file.Close()
	if p.traceStop != nil {
		p.traceStop.Stop()
	}
	p.stopTrace()
}
