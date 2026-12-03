package owner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestLiveOwnerInlineLogin(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_LOGIN") != "1" {
		t.Skip("set FENNEC_LIVE_LOGIN=1 to evaluate the real owner model")
	}
	store, project := setup(t)
	store.Now = nil
	request, err := store.CreateRequest(project.ID, "person", "Connect GitHub", "Connect GitHub")
	if err != nil {
		t.Fatal(err)
	}
	screen, err := store.PostComputer(project.ID, "Please sign in to GitHub", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Complete(project.ID, request.Number, request.Session, request.Agent, fmt.Sprintf("Please sign in to GitHub in channel message #%d. I need the person to log in before I can continue.", screen.ID), board.NeedsYou)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.PostMain(project.ID, "person", "请把登录入口和确认放在同一条消息里，我在这里操作", false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	runOwner(t, ctx, Runner{Store: store, Magpie: NewMagpie(), Agenda: AgendaConfig{Off: true}})
	waitFor(t, 3*time.Minute, func() bool {
		channel, _ := store.Main(project.ID)
		return !channel.Working && len(channel.MainPending()) == 0
	})
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	var latest board.MainMessage
	for _, message := range channel.Messages {
		if !message.System && !message.Quiet {
			latest = message
		}
	}
	if latest.Computer == nil || latest.Computer.State != "active" || latest.Form == nil && latest.Proposal == nil || !strings.Contains(latest.Body, "登录") {
		t.Fatalf("real owner did not produce one Chinese inline login request: %+v", latest)
	}
}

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
