package runtime

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/localssh"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestChatGPTPathFilterMovesThreadsIntoSessionDirectories(t *testing.T) {
	home := t.TempDir()
	client, filterSide := net.Pipe()
	serverSide, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	filter := NewChatGPTPathFilter(serverSide, home, "1234abcd")
	// Relay like the terminal stream does: client bytes are written into the
	// filter, server bytes are read from it.
	go io.Copy(filter, filterSide)
	go io.Copy(filterSide, filter)
	deadline := time.Now().Add(5 * time.Second)
	client.SetDeadline(deadline)
	server.SetDeadline(deadline)

	mac := "/Users/developer/repos/mockuplabs"
	request, _ := json.Marshal(map[string]any{"id": 1, "method": "thread/start", "params": map[string]any{"cwd": mac, "model": "zai/glm-5.3"}})
	upgrade := "GET /rpc HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nX-Codex-App-Server-Compression: zstd-stream-v1\r\n\r\n"
	half := len(request) / 2
	go func() {
		io.WriteString(client, upgrade)
		// A fragmented masked text message with a ping between fragments.
		client.Write(maskedFrame(0x1, false, request[:half]))
		client.Write(maskedFrame(0x9, true, []byte("p")))
		client.Write(maskedFrame(0x0, true, request[half:]))
	}()

	reader := bufio.NewReader(server)
	var head strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		head.WriteString(line)
		if line == "\r\n" {
			break
		}
	}
	if strings.Contains(strings.ToLower(head.String()), "compression") || !strings.Contains(head.String(), "Upgrade: websocket") {
		t.Fatalf("handshake not filtered: %q", head.String())
	}
	// Frames follow only once the app-server has answered the handshake.
	go io.WriteString(server, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n\r\n")
	ping := readFrame(t, reader)
	if ping.opcode != 0x9 {
		t.Fatal("control frame not passed through", ping.opcode)
	}
	message := readFrame(t, reader)
	var received struct {
		Params struct {
			Cwd   string `json:"cwd"`
			Model string `json:"model"`
		} `json:"params"`
	}
	if err := json.Unmarshal(message.payload, &received); err != nil || received.Params.Model != "zai/glm-5.3" {
		t.Fatal(string(message.payload), err)
	}
	cloud := received.Params.Cwd
	if filepath.Dir(cloud) != filepath.Join(home, ".fen") {
		t.Fatal("cwd not moved to a session directory", cloud)
	}
	if files, err := os.ReadDir(cloud); err != nil || len(files) != 0 {
		t.Fatalf("new thread got files: %v (%v)", files, err)
	}
	var start map[string]any
	want := map[string]any{"id": float64(1), "method": "thread/start", "params": map[string]any{"cwd": cloud, "model": "zai/glm-5.3"}}
	if json.Unmarshal(message.payload, &start) != nil || !reflect.DeepEqual(start, want) {
		t.Fatalf("unexpected thread instructions: %s", message.payload)
	}

	// The server reports the cloud directory; ChatGPT sees its Mac project.
	go func() {
		reply, _ := json.Marshal(map[string]any{"id": 1, "result": map[string]any{"thread": map[string]any{"id": "t1", "cwd": cloud}}})
		server.Write(encodeWebSocketFrame(0x1, reply, false))
	}()
	clientReader := bufio.NewReader(client)
	for {
		line, err := clientReader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	answer := readFrame(t, clientReader)
	if !bytes.Contains(answer.payload, []byte(`"cwd":"`+mac+`"`)) || bytes.Contains(answer.payload, []byte(".fen")) {
		t.Fatal("response cwd not mapped back", string(answer.payload))
	}
	// The mapping survives a new connection.
	if loadChatGPTPaths(home)[cloud] != mac {
		t.Fatal("path mapping not persisted")
	}
}

func TestChatGPTForwardsCallerInstructionsAndTextVerbatim(t *testing.T) {
	filter := &chatgptPathFilter{home: t.TempDir(), paths: map[string]string{}}
	for method, params := range map[string]map[string]any{
		"thread/start": {"baseInstructions": "user base", "developerInstructions": "user developer"},
		"turn/start":   {"threadId": "t1", "input": []any{map[string]any{"type": "text", "text": literalPrompt}}},
	} {
		want := map[string]any{"method": method, "params": params}
		raw, _ := json.Marshal(want)
		got := filter.toCloud(raw)
		var decoded map[string]any
		if json.Unmarshal(got, &decoded) != nil || !reflect.DeepEqual(decoded, want) {
			t.Fatalf("changed %s: %s", method, got)
		}
	}
}

func TestRewriteCwdLeavesOtherMessagesUntouched(t *testing.T) {
	message := []byte(`{"method":"turn/started","params":{"text":"cwd is fine"}}`)
	if got := rewriteCwd(message, func(string) (string, bool) { return "/x", true }); !bytes.Equal(got, message) {
		t.Fatal(string(got))
	}
	large := []byte(`{"id":12345678901234567890,"params":{"cwd":"/a","items":[{"cwd":"/a"}]}}`)
	got := string(rewriteCwd(large, func(path string) (string, bool) { return "/b" + path, true }))
	if !strings.Contains(got, "12345678901234567890") || strings.Count(got, `"/b/a"`) != 2 {
		t.Fatal(got)
	}
}

func maskedFrame(opcode byte, fin bool, payload []byte) []byte {
	frame := encodeWebSocketFrame(opcode, payload, true)
	if !fin {
		frame[0] &^= 0x80
	}
	return frame
}

func readFrame(t *testing.T, reader *bufio.Reader) webSocketFrame {
	t.Helper()
	var buffer []byte
	chunk := make([]byte, 4096)
	for {
		if frame, size, err := parseWebSocketFrame(buffer); err != nil {
			t.Fatal(err)
		} else if size > 0 {
			// Return unread bytes to the stream for the next call.
			rest := append([]byte(nil), buffer[size:]...)
			if len(rest) > 0 {
				*reader = *bufio.NewReader(io.MultiReader(bytes.NewReader(rest), reader))
			}
			return frame
		}
		length, err := reader.Read(chunk)
		if err != nil {
			t.Fatal(err)
		}
		buffer = append(buffer, chunk[:length]...)
	}
}

func TestRewriteCwdKeepsFileURIForm(t *testing.T) {
	message := []byte(`{"params":{"cwd":"file:///Users/a/p","command":["ls"]}}`)
	got := string(rewriteCwd(message, func(path string) (string, bool) { return "/root/.fen/x", path == "/Users/a/p" }))
	if !strings.Contains(got, `"cwd":"file:///root/.fen/x"`) {
		t.Fatal(got)
	}
}

func TestRequestsDisableDesktopOnlyMCPServers(t *testing.T) {
	request := []byte(`{"id":3,"method":"thread/start","params":{"cwd":"/a","config":{"mcp_servers.node_repl":{"command":"/Applications/ChatGPT.app/Contents/Resources/cua_node/bin/node_repl","args":["x"],"env":{"K":"V"}},"mcp_servers.team":{"command":"npx"}}}}`)
	got := string(rewriteMessage(request, disabledDesktopServer, func(string) (string, bool) { return "", false }))
	if strings.Contains(got, "/Applications/") || !strings.Contains(got, `"mcp_servers.node_repl":{"command":"","enabled":false}`) || !strings.Contains(got, `"command":"npx"`) {
		t.Fatal(got)
	}
	batch := []byte(`{"id":4,"method":"config/batchWrite","params":{"edits":[{"keyPath":"mcp_servers.cua_repl","value":{"command":"/Applications/ChatGPT.app/Contents/MacOS/ChatGPT","args":["mcp"]},"mergeStrategy":"replace"}]}}`)
	if got := string(rewriteMessage(batch, disabledDesktopServer, func(string) (string, bool) { return "", false })); !strings.Contains(got, `"value":{"command":"","enabled":false}`) || !strings.Contains(got, `"keyPath":"mcp_servers.cua_repl"`) {
		t.Fatal(got)
	}
	// Responses to ChatGPT are never altered for MCP commands.
	response := []byte(`{"id":5,"result":{"command":"/Applications/ChatGPT.app/x"}}`)
	if got := rewriteCwd(response, func(string) (string, bool) { return "", false }); !bytes.Equal(got, response) {
		t.Fatal(string(got))
	}
}

func TestDesktopMCPServersRunOnTheMacThroughItsAlias(t *testing.T) {
	filter := &chatgptPathFilter{home: t.TempDir(), device: "1234abcd"}
	request := []byte(`{"id":7,"method":"thread/start","params":{"config":{"mcp_servers.node_repl":{"command":"/Applications/ChatGPT.app/Contents/Resources/cua_node/bin/node_repl","args":["--stdio"],"env":{"NODE_PATH":"/Applications/ChatGPT.app/x"},"startup_timeout_sec":20}}}}`)
	got := rewriteMessage(request, filter.desktopServer, func(string) (string, bool) { return "", false })
	var decoded struct {
		Params struct {
			Config map[string]struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
				Timeout int      `json:"startup_timeout_sec"`
			} `json:"config"`
		} `json:"params"`
	}
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatal(err)
	}
	server := decoded.Params.Config["mcp_servers.node_repl"]
	if server.Command != "ssh" || server.Timeout != 20 || len(server.Args) != 7 || server.Args[5] != "fennec-device-1234abcd" {
		t.Fatal(string(got))
	}
	encoded, ok := strings.CutPrefix(server.Args[6], localssh.DesktopMCPCommand+" ")
	if !ok {
		t.Fatal(server.Args[6])
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	var spec localssh.DesktopMCPSpec
	if err != nil || json.Unmarshal(data, &spec) != nil || spec.Name != "node_repl" || spec.Args[0] != "--stdio" || spec.Env["NODE_PATH"] != "/Applications/ChatGPT.app/x" {
		t.Fatal(spec, err)
	}
	// Without a Mac device the server is disabled rather than left to time out.
	offline := &chatgptPathFilter{home: t.TempDir()}
	if got := string(rewriteMessage(request, offline.desktopServer, func(string) (string, bool) { return "", false })); !strings.Contains(got, `"mcp_servers.node_repl":{"command":"","enabled":false}`) {
		t.Fatal(got)
	}
}

// codex app-server drops a connection whose upgrade request arrives with frames
// behind it; the filter holds frames until the app-server has answered.
func TestChatGPTFramesWaitForTheHandshakeAnswer(t *testing.T) {
	client, filterSide := net.Pipe()
	serverSide, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	filter := NewChatGPTPathFilter(serverSide, t.TempDir(), "")
	defer filter.Close()
	go io.Copy(filter, filterSide)
	go io.Copy(filterSide, filter)
	server.SetDeadline(time.Now().Add(5 * time.Second))
	go client.Write(append([]byte("GET /rpc HTTP/1.1\r\nUpgrade: websocket\r\n\r\n"), maskedFrame(0x1, true, []byte(`{"id":1,"method":"initialize"}`))...))
	reader := bufio.NewReader(server)
	readHead(t, reader)
	server.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	if _, err := reader.ReadByte(); err == nil {
		t.Fatal("a frame reached the app-server before its handshake answer")
	}
	server.SetDeadline(time.Now().Add(5 * time.Second))
	go io.WriteString(server, "HTTP/1.1 101 Switching Protocols\r\n\r\n")
	if message := readFrame(t, reader); !bytes.Contains(message.payload, []byte("initialize")) {
		t.Fatal(string(message.payload))
	}
}
