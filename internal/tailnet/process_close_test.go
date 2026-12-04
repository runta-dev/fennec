package tailnet

import (
	"context"
	"os/exec"
	"sync"
	"testing"
	"time"
)

func TestProcessConnectionConcurrentClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	command := exec.CommandContext(ctx, "sh", "-c", "cat")
	writer, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	connection := &processConn{command: command, writer: writer, reader: reader}
	t.Cleanup(func() { command.Process.Kill() })
	var wait sync.WaitGroup
	for count := 0; count < 8; count++ {
		wait.Add(1)
		go func() { defer wait.Done(); connection.Close() }()
	}
	cancel()
	done := make(chan struct{})
	go func() { wait.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("concurrent connection close blocked")
	}
}
