package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
)

type client struct {
	name    string
	conn    *websocket.Conn
	replies chan map[string]any
}

func dial(socket string) (*websocket.Conn, error) {
	dialer := websocket.Dialer{NetDial: func(network, address string) (net.Conn, error) { return net.Dial("unix", socket) }}
	conn, _, err := dialer.Dial("ws://localhost/", nil)
	return conn, err
}

func connect(name, socket string) *client {
	conn, err := dial(socket)
	if err != nil {
		panic(err)
	}
	peer := &client{name, conn, make(chan map[string]any, 100)}
	go func() {
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var message map[string]any
			json.Unmarshal(data, &message)
			fmt.Printf("%s RX %s\n", name, data)
			if message["id"] != nil {
				peer.replies <- message
			}
		}
	}()
	peer.call(1, "initialize", map[string]any{"clientInfo": map[string]any{"name": "fen1130_" + name, "version": "1"}, "capabilities": map[string]any{"experimentalApi": true}})
	conn.WriteJSON(map[string]any{"method": "initialized"})
	return peer
}

func (peer *client) call(id int, method string, params any) map[string]any {
	fmt.Printf("%s TX %s\n", peer.name, method)
	peer.conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params})
	select {
	case reply := <-peer.replies:
		if reply["error"] != nil {
			panic(fmt.Sprint(reply["error"]))
		}
		return reply
	case <-time.After(15 * time.Second):
		panic("timeout: " + method)
	}
}

func main() {
	root, err := os.MkdirTemp("", "fenbase-attach-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)
	binary, err := exec.LookPath("codex")
	if err != nil {
		panic(err)
	}
	home := filepath.Join(root, "home")
	os.MkdirAll(home, 0700)
	workspace := filepath.Join(root, "work")
	os.MkdirAll(workspace, 0700)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer listener.Close()
	var calls atomic.Int32
	go http.Serve(listener, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		fmt.Printf("MOCK %s %s\n", request.Method, request.URL.Path)
		io.Copy(io.Discard, request.Body)
		writer.Header().Set("Content-Type", "text/event-stream")
		index := calls.Add(1)
		marker := fmt.Sprintf("FEN1130_STREAM_%d_OK", index)
		messageID := fmt.Sprintf("msg_fen1130_%d", index)
		message := map[string]any{"id": messageID, "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": marker, "annotations": []any{}}}}
		events := []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": "resp_fen1130", "status": "in_progress", "output": []any{}}},
			{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "msg_fen1130", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}},
			{"type": "response.content_part.added", "item_id": "msg_fen1130", "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}},
			{"type": "response.output_text.delta", "item_id": "msg_fen1130", "output_index": 0, "content_index": 0, "delta": "FEN1130_STREAM_OK"},
			{"type": "response.output_text.done", "item_id": "msg_fen1130", "output_index": 0, "content_index": 0, "text": "FEN1130_STREAM_OK"},
			{"type": "response.output_item.done", "output_index": 0, "item": message},
			{"type": "response.completed", "response": map[string]any{"id": "resp_fen1130", "status": "completed", "output": []any{message}, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15}}},
		}
		for _, event := range events {
			data, _ := json.Marshal(event)
			data = []byte(strings.ReplaceAll(strings.ReplaceAll(string(data), "msg_fen1130\"", messageID+"\""), "FEN1130_STREAM_OK", marker))
			fmt.Fprintf(writer, "data: %s\n\n", data)
			writer.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
	config := fmt.Sprintf("model = \"fen1130-mock\"\nmodel_provider = \"fen1130\"\n[model_providers.fen1130]\nname = \"fen1130\"\nbase_url = \"http://%s/v1\"\nwire_api = \"responses\"\nrequires_openai_auth = false\n[projects.%q]\ntrust_level = \"trusted\"\n", listener.Addr(), workspace)
	os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600)
	environment := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "CODEX_HOME=" + home, "FENNEC_TEST_MODE=1", "FENNEC_PURPOSE=isolated-v1"}
	run := func(args ...string) {
		command := exec.Command(binary, args...)
		command.Env = environment
		output, err := command.CombinedOutput()
		fmt.Printf("COMMAND %v\n%s\n", args, output)
		if err != nil {
			panic(err)
		}
	}
	run("app-server", "daemon", "stop")
	run("app-server", "daemon", "start")
	defer run("app-server", "daemon", "stop")
	socket := filepath.Join(home, "app-server-control/app-server-control.sock")
	first := connect("A", socket)
	defer first.conn.Close()
	started := first.call(2, "thread/start", map[string]any{"cwd": workspace, "approvalPolicy": "never", "sandbox": "read-only"})
	thread := started["result"].(map[string]any)["thread"].(map[string]any)["id"].(string)
	fmt.Println("THREAD", thread)
	first.call(10, "turn/start", map[string]any{"threadId": thread, "input": []any{map[string]any{"type": "text", "text": "Seed the persisted test thread.", "text_elements": []any{}}}})
	time.Sleep(2 * time.Second)
	second := connect("B", socket)
	defer second.conn.Close()
	second.call(2, "thread/resume", map[string]any{"threadId": thread})
	spyPath := filepath.Join(root, "tui.sock")
	os.Remove(spyPath)
	spy, err := net.Listen("unix", spyPath)
	if err != nil {
		panic(err)
	}
	defer spy.Close()
	var lock sync.Mutex
	tuiAttached := make(chan struct{}, 1)
	go http.Serve(spy, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upgrader := websocket.Upgrader{CheckOrigin: func(request *http.Request) bool { return true }}
		frontend, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		backend, err := dial(socket)
		if err != nil {
			panic(err)
		}
		defer frontend.Close()
		defer backend.Close()
		go func() {
			for {
				kind, data, err := frontend.ReadMessage()
				if err != nil {
					return
				}
				fmt.Printf("TUI TX %s\n", data)
				backend.WriteMessage(kind, data)
				if strings.Contains(string(data), "thread/resume") {
					select {
					case tuiAttached <- struct{}{}:
					default:
					}
				}
			}
		}()
		for {
			kind, data, err := backend.ReadMessage()
			if err != nil {
				return
			}
			fmt.Printf("TUI RX %s\n", data)
			frontend.WriteMessage(kind, data)
		}
	}))
	command := exec.Command(binary, "--remote", "unix://"+spyPath, "--no-alt-screen", "-C", workspace, "resume", thread)
	command.Env = environment
	terminal, err := pty.StartWithSize(command, &pty.Winsize{Rows: 40, Cols: 140})
	if err != nil {
		panic(err)
	}
	defer terminal.Close()
	defer command.Process.Kill()
	var rendered strings.Builder
	go func() {
		buffer := make([]byte, 8192)
		for {
			count, err := terminal.Read(buffer)
			if err != nil {
				return
			}
			text := string(buffer[:count])
			lock.Lock()
			rendered.WriteString(text)
			lock.Unlock()
			if strings.Contains(text, "\x1b[6n") {
				terminal.Write([]byte("\x1b[1;1R"))
			}
		}
	}()
	select {
	case <-tuiAttached:
		fmt.Println("TUI_RESUME_OBSERVED")
	case <-time.After(12 * time.Second):
		fmt.Println("TUI_RESUME_TIMEOUT")
	}
	time.Sleep(2 * time.Second)
	first.call(3, "turn/start", map[string]any{"threadId": thread, "input": []any{map[string]any{"type": "text", "text": "Reply with the test marker.", "text_elements": []any{}}}})
	time.Sleep(5 * time.Second)
	second.call(4, "thread/read", map[string]any{"threadId": thread, "includeTurns": true})
	terminal.Write([]byte("Continue this same thread from the native TUI."))
	time.Sleep(400 * time.Millisecond)
	terminal.Write([]byte("\r"))
	time.Sleep(5 * time.Second)
	first.conn.Close()
	second.call(5, "thread/loaded/list", map[string]any{})
	lock.Lock()
	os.WriteFile(filepath.Join(root, "tui-render.txt"), []byte(rendered.String()), 0600)
	fmt.Println("TUI_RENDERED_LIVE_MARKER", strings.Contains(rendered.String(), "FEN1130_STREAM_2_OK"))
	lock.Unlock()
	terminal.Write([]byte{3, 3})
	time.Sleep(time.Second)
}
