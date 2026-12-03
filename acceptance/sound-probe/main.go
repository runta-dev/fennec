package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var lock sync.Mutex
var preferences = map[string]any{"notification_sounds": true, "revision": 1, "theme": "dark", "language": "zh-CN", "rail_default": 320}

func main() {
	root := os.Args[1]
	socket := filepath.Join(root, ".config/fennec/ipc/control.sock")
	check(os.MkdirAll(filepath.Dir(socket), 0700))
	save(root)
	listener, err := net.Listen("unix", socket)
	check(err)
	defer listener.Close()
	fmt.Println("READY", socket)
	for {
		connection, err := listener.Accept()
		check(err)
		go serve(connection, root)
	}
}

func save(root string) {
	data, err := json.Marshal(preferences)
	check(err)
	check(os.WriteFile(filepath.Join(root, ".config/fennec/desktop-settings.json"), data, 0600))
}

func serve(connection net.Conn, root string) {
	defer connection.Close()
	var request struct {
		ID     string         `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if json.NewDecoder(connection).Decode(&request) != nil {
		return
	}
	if request.Method == "desktop.settings.watch" {
		time.Sleep(time.Second)
	}
	if path, _ := request.Params["path"].(string); strings.HasPrefix(path, "/v1/main/heads") || strings.Contains(path, "/main/wait") {
		time.Sleep(250 * time.Millisecond)
	}
	lock.Lock()
	defer lock.Unlock()
	var result any = map[string]any{}
	switch request.Method {
	case "board.context":
		result = map[string]any{"scope": "local"}
	case "desktop.settings.set":
		for key, value := range request.Params {
			preferences[key] = value
		}
		preferences["revision"] = preferences["revision"].(int) + 1
		save(root)
		fmt.Println("PREFERENCES", preferences)
		result = preferences
	case "desktop.settings.get", "desktop.settings.watch":
		result = preferences
	case "account.profile":
		result = map[string]any{"display_name": "Fennec QA"}
	case "board.local.call", "board.call":
		path, _ := request.Params["path"].(string)
		var messages []map[string]any
		if data, err := os.ReadFile(filepath.Join(root, "messages.json")); err == nil {
			_ = json.Unmarshal(data, &messages)
		}
		last := len(messages)
		head := map[string]any{"next": last + 1, "agent": last, "notify": last, "revision": last, "notify_rev": 0}
		switch {
		case strings.HasPrefix(path, "/v1/main/heads"):
			result = map[string]any{"stamp": fmt.Sprint(last), "heads": map[string]any{"fen796": head}}
		case path == "/v1/projects":
			result = []map[string]any{{"id": "fen796", "key": "FEN", "name": "Fennec", "color": "#f38d25", "workers": []any{}}}
		case strings.HasSuffix(path, "/main/head"):
			result = head
		case strings.Contains(path, "/main"):
			if messages == nil {
				messages = []map[string]any{}
			}
			result = map[string]any{"messages": messages, "next": last + 1, "revision": last, "notify_rev": 0, "working": false}
		case strings.HasSuffix(path, "/requests"), strings.Contains(path, "/requests?"):
			result = []any{}
		case path == "/v1/projects/fen796":
			result = map[string]any{"id": "fen796", "key": "FEN", "name": "Fennec", "color": "#f38d25"}
		default:
			result = map[string]any{}
		}
	default:
		fmt.Println("RPC", request.Method)
	}
	_ = json.NewEncoder(connection).Encode(map[string]any{"version": 1, "id": request.ID, "result": result})
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
