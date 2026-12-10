package main

import (
	"context"
	"fennec/internal/terminalstream"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// The diagnostic link adds propagation delay, not serial per-packet latency.
// Bounded queues preserve backpressure. It never substitutes for WAN samples.
func delayStream(ctx context.Context, source io.ReadCloser, delay time.Duration) io.ReadCloser {
	type chunk struct {
		data []byte
		due  time.Time
		err  error
	}
	queue := make(chan chunk, 256)
	reader, writer := io.Pipe()
	go func() {
		defer close(queue)
		for {
			data := make([]byte, 4096)
			n, err := source.Read(data)
			select {
			case queue <- chunk{data[:n], time.Now().Add(delay), err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer writer.Close()
		for part := range queue {
			timer := time.NewTimer(max(0, time.Until(part.due)))
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return
			}
			if _, err := writer.Write(part.data); err != nil {
				return
			}
			if part.err != nil {
				writer.CloseWithError(part.err)
				return
			}
		}
	}()
	context.AfterFunc(ctx, func() { source.Close(); reader.Close(); writer.Close() })
	return reader
}

type simulatedLink struct {
	transport *terminalstream.Transport
	cancel    context.CancelFunc
	command   *exec.Cmd
}

func startSimulated(ctx context.Context) (*simulatedLink, error) {
	ctx, cancel := context.WithCancel(ctx)
	binary := *remote
	if binary == "" {
		binary, _ = os.Executable()
	}
	args := []string{"-role", "server", "-home", *home, "-profile", *profile,
		"-service-env", *serviceEnv, "-budget", strconv.Itoa(*budget), "-timeout", deadline.String()}
	if *keepProfile {
		args = append(args, "-keep-profile=true")
	}
	command := exec.CommandContext(ctx, binary, args...)
	input, err := command.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		input.Close()
		cancel()
		return nil, err
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		input.Close()
		output.Close()
		cancel()
		return nil, err
	}
	upReader, upWriter := io.Pipe()
	up := delayStream(ctx, upReader, *simulatedRTT/2)
	go func() { io.Copy(input, up); input.Close() }()
	transport := terminalstream.StartPipes(upWriter, delayStream(ctx, output, *simulatedRTT/2))
	link := &simulatedLink{transport, cancel, command}
	if err := transport.Ready(ctx); err != nil {
		link.close()
		return nil, err
	}
	return link, nil
}
func (l *simulatedLink) read(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(*home, name))
}
func (l *simulatedLink) clock(int) (float64, float64, error) {
	return 0, float64(*simulatedRTT) / float64(time.Millisecond), nil
}
func (l *simulatedLink) socket(ctx context.Context) (net.Conn, error) {
	return l.transport.DialSocket(ctx, terminalstream.SocketComputer, "")
}
func (l *simulatedLink) bulkSocket(ctx context.Context) (net.Conn, error) {
	return l.transport.DialSocket(ctx, terminalstream.SocketPreview, "")
}
func (l *simulatedLink) close() {
	l.transport.Close()
	l.cancel()
	l.command.Wait()
	stopService(*home)
	removeTempProfile(*profile)
	if *budget > 0 {
		stopPID(filepath.Join(*home, "broker", "broker.pid"))
	}
}
