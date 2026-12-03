package discord

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWebReadListsAndReadsPersonalConversation(t *testing.T) {
	home := t.TempDir()
	channelID := "333333333333333333"
	messageID := strconv.FormatInt((time.Now().UnixMilli()-1420070400000)<<22, 10)
	upgrader := websocket.Upgrader{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/devtools/", func(writer http.ResponseWriter, request *http.Request) {
		connection, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		defer connection.Close()
		for {
			var command struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
				Params struct {
					Expression string `json:"expression"`
				} `json:"params"`
			}
			if err := connection.ReadJSON(&command); err != nil {
				return
			}
			result := map[string]any{}
			if command.Method == "Target.createTarget" {
				result["targetId"] = "test"
			}
			if command.Method == "Runtime.evaluate" {
				var value any = true
				switch expression := command.Params.Expression; {
				case expression == jsInspectState:
					value = webPageState{HasApp: true, DMCount: 1, SelfID: "111111111111111111"}
				case expression == jsListDMs:
					value = []webDMChannel{{ID: channelID, Name: "Boss Server Tag: TEST"}}
				case strings.Contains(expression, "const items ="):
					value = []webDOMMessage{{ID: messageID, Author: "Boss", Content: "Read directly"}}
				case strings.Contains(expression, "window.location.pathname"):
					value = map[string]string{"path": "/channels/@me/" + channelID}
				}
				result["result"] = map[string]any{"value": value}
			}
			if err := connection.WriteJSON(map[string]any{"id": command.ID, "result": result}); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/json/close/test", func(http.ResponseWriter, *http.Request) {})
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	socket := filepath.Join(home, ".fen", "computer", "service.sock")
	if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
		t.Fatal(err)
	}
	unixListener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	cdpServer := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(writer).Encode(sharedCDPInfo{Port: listener.Addr().(*net.TCPAddr).Port, WSURL: "ws://" + listener.Addr().String() + "/devtools/browser/test"})
	})}
	go func() { _ = cdpServer.Serve(unixListener) }()
	defer cdpServer.Close()

	listed, err := WebRead(context.Background(), WebReadOptions{Home: home})
	if err != nil || len(listed.Conversations) != 1 || listed.Conversations[0].Name != "Boss Server Tag: TEST" {
		t.Fatalf("list: %+v, %v", listed, err)
	}
	read, err := WebRead(context.Background(), WebReadOptions{Home: home, Conversation: "Boss"})
	if err != nil {
		t.Fatal(err)
	}
	if read.Conversation == nil || len(read.Messages) != 1 || read.Messages[0].Content != "Read directly" || read.Messages[0].Timestamp == "" {
		t.Fatalf("read: %+v", read)
	}
}
