package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"fennec/internal/proptest"
	"github.com/gorilla/websocket"
)

// The poll keeps reusing its saved Discord tab while it is alive, closes only
// tabs it created itself, and never touches other pages in the shared browser.
func TestPropertyWebPollTabOwnership(t *testing.T) {
	home := t.TempDir()
	var mu sync.Mutex
	alive := map[string]bool{}
	var closed []string
	listBroken := false
	created := 0
	upgrader := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/devtools/", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var command struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
			}
			if conn.ReadJSON(&command) != nil {
				return
			}
			result := map[string]any{}
			if command.Method == "Target.createTarget" {
				mu.Lock()
				created++
				id := fmt.Sprintf("new%d", created)
				alive[id] = true
				mu.Unlock()
				result["targetId"] = id
			}
			if conn.WriteJSON(map[string]any{"id": command.ID, "result": result}) != nil {
				return
			}
		}
	})
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if listBroken {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		var pages []map[string]string
		for id := range alive {
			pages = append(pages, map[string]string{"id": id, "type": "page", "url": "https://discord.com/channels/@me"})
		}
		_ = json.NewEncoder(w).Encode(pages)
	})
	mux.HandleFunc("/json/close/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := strings.TrimPrefix(r.URL.Path, "/json/close/")
		closed = append(closed, id)
		delete(alive, id)
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	socket := filepath.Join(home, ".fen", "computer", "service.sock")
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	unixListener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	cdpServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(sharedCDPInfo{Port: port, WSURL: fmt.Sprintf("ws://127.0.0.1:%d/devtools/browser/x", port)})
	})}
	go func() { _ = cdpServer.Serve(unixListener) }()
	defer cdpServer.Close()

	iteration := 0
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		iteration++
		force := iteration%4 == 0
		idPath := filepath.Join(home, ".fen", "discord", fmt.Sprintf("tab-%d", iteration))
		var ours, foreign []string
		mu.Lock()
		clear(alive)
		closed = nil
		listBroken = !force && r.Intn(6) == 0
		ownTabs := r.Intn(4)
		if force && ownTabs == 0 {
			ownTabs = 1
		}
		for i := range ownTabs {
			id := fmt.Sprintf("ours%d-%d", iteration, i)
			ours = append(ours, id)
			alive[id] = r.Intn(3) != 0 || force && i == 0
		}
		for i := range r.Intn(4) {
			id := fmt.Sprintf("user%d-%d", iteration, i)
			foreign = append(foreign, id)
			alive[id] = true
		}
		for id, up := range alive {
			if !up {
				delete(alive, id)
			}
		}
		wasAlive := maps.Clone(alive)
		mu.Unlock()
		if err := os.MkdirAll(filepath.Dir(idPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(idPath+".created", []byte(strings.Join(ours, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		saved := ""
		if len(ours) > 0 && (force || r.Intn(4) != 0) {
			saved = proptest.Pick(r, ours...)
			if force {
				saved = ours[0]
			}
			if err := os.WriteFile(idPath, []byte(saved+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		fresh := !force && r.Intn(4) == 0
		session, reused, err := attachPersistentTab(context.Background(), home, idPath, "https://discord.com/channels/@me", fresh)
		if err != nil {
			t.Fatal(err)
		}
		session.Close()
		mu.Lock()
		gotClosed := slices.Clone(closed)
		mu.Unlock()
		scenario := fmt.Sprintf("ours=%v foreign=%v alive=%v saved=%q fresh=%t listBroken=%t", ours, foreign, wasAlive, saved, fresh, listBroken)
		wantReuse := !fresh && saved != "" && wasAlive[saved] && !listBroken
		if reused != wantReuse {
			t.Fatalf("%s: reused=%t", scenario, reused)
		}
		for _, id := range gotClosed {
			if !slices.Contains(ours, id) {
				t.Fatalf("%s: closed a tab it did not create: %s (closed %v)", scenario, id, gotClosed)
			}
		}
		if !listBroken {
			for _, id := range ours {
				if wasAlive[id] && (id == saved && wantReuse) == slices.Contains(gotClosed, id) {
					t.Fatalf("%s: tab %s closed=%t", scenario, id, slices.Contains(gotClosed, id))
				}
			}
		}
		current, _ := os.ReadFile(idPath)
		if wantReuse != (strings.TrimSpace(string(current)) == saved) {
			t.Fatalf("%s: saved tab is now %q", scenario, current)
		}
	})
}
