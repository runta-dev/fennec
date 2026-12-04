package fennecmobile

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"golang.org/x/crypto/ssh"
)

func TestIOSUsageReportsOnAdoptedReconnect(t *testing.T) {
	commands := make(chan string, 2)
	handle := func(pending ssh.NewChannel) {
		channel, requests, err := pending.Accept()
		if err != nil {
			return
		}
		defer channel.Close()
		for request := range requests {
			if request.Type != "exec" {
				_ = request.Reply(false, nil)
				continue
			}
			var payload struct{ Command string }
			_ = ssh.Unmarshal(request.Payload, &payload)
			_ = request.Reply(true, nil)
			_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{}))
			if strings.Contains(payload.Command, " board-call ") {
				commands <- payload.Command
			}
			return
		}
	}
	old := pipeClient(t, false)
	fresh := pipeClient(t, true, handle)
	sessions := suspended(t, old, func(context.Context) (*ssh.Client, string, string, error) {
		return fresh, "r1", "t", nil
	})
	if err := sessions.settle(context.Background()); err != nil {
		t.Fatal(err)
	}
	want, err := boardScript(http.MethodPost, board.IOSUsagePath)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-commands:
		if got != want {
			t.Fatalf("command = %q, want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reconnected without reporting iOS usage")
	}
}
