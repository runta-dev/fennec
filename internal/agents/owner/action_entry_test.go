package owner

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestWorkerLoginRequestHasInlineEntry(t *testing.T) {
	for _, tool := range []string{"form", "thread"} {
		t.Run(tool, func(t *testing.T) {
			store, project := setup(t)
			request, err := store.CreateRequest(project.ID, "person", "Connect Discord", "Connect Discord")
			if err != nil {
				t.Fatal(err)
			}
			_, err = store.Complete(project.ID, request.Number, request.Session, request.Agent, "Please scan the QR code to log in.", board.NeedsYou)
			if err != nil {
				t.Fatal(err)
			}
			screen, err := store.PostComputer(project.ID, "Please scan the QR code", strings.Repeat("a", 32))
			if err != nil {
				t.Fatal(err)
			}
			var context strings.Builder
			writeMessage(&context, screen, time.UTC)
			if !strings.Contains(context.String(), fmt.Sprintf("entry.computer_message=%d", screen.ID)) {
				t.Fatal("owner cannot discover the screen")
			}
			tools := Tools{Store: store, Project: project.ID, Author: "person"}
			input := map[string]any{"question": "请在这里扫码登录 Discord"}
			entry := &board.ActionEntry{ComputerMessage: screen.ID}
			if tool == "form" {
				input["form"] = board.MessageForm{Kind: "task", Number: request.Number, Entry: entry}
			} else {
				input["action"], input["kind"], input["ref"], input["approve"], input["entry"] = "ask", "action", fmt.Sprintf("%s-%d", project.Key, request.Number), "Signed in", entry
			}
			raw, _ := json.Marshal(input)
			if _, err := tools.Call(tool, raw); err != nil {
				t.Fatal(err)
			}
			channel, _ := store.Main(project.ID)
			if len(channel.Messages) != 1 {
				t.Fatalf("split login request into %d messages", len(channel.Messages))
			}
			message := channel.Messages[0]
			if message.Computer == nil || message.Computer.State != "active" || message.Form == nil && message.Proposal == nil || message.Body != input["question"] {
				t.Fatalf("missing inline login: %+v", message)
			}
		})
	}
}
