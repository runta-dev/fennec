package stackdump

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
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

type cpuProfile struct{ file *os.File }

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
	return &cpuProfile{file: f}, nil
}

func (p *cpuProfile) stop() {
	pprof.StopCPUProfile()
	p.file.Close()
}
