package fenbase

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func adminFixture(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.AddUser("root", "test-password-root", true); err != nil {
		t.Fatal(err)
	}
	if err = store.AddUser("bob", "test-password-bob", false); err != nil {
		t.Fatal(err)
	}
	bob, _ := userByName(store.Snapshot(), "bob")
	workspace, err := store.CreateWorkspace(bob, "foo")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Update(func(state *State) error {
		state.Sessions["s1"] = Session{ID: "s1", Workspace: workspace.ID, Harness: "codex", Owner: bob.ID, State: "stopped", Created: time.Now().UTC()}
		state.DeletedSessions = 2
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(store, Config{HBA: []HBARule{{"127.0.0.0/8", "*", "*", "scram-sha-256"}}})
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(func() { httpServer.Close(); server.Close() })
	return server, httpServer
}

func TestAdminStatusOperationRequiresAdministrator(t *testing.T) {
	_, httpServer := adminFixture(t)
	endpoint := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/v1"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bob, err := Dial(ctx, ConnectionURI{Endpoint: endpoint, Username: "bob", Password: "test-password-bob", Workspace: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	if err = bob.Call(ctx, "admin.status", "", map[string]any{}, nil); err == nil || !strings.Contains(err.Error(), "administrator required") {
		t.Fatalf("non-administrator read admin.status: %v", err)
	}
	root, err := Dial(ctx, ConnectionURI{Endpoint: endpoint, Username: "root", Password: "test-password-root", Workspace: ""})
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var status AdminStatus
	if err = root.Call(ctx, "admin.status", "", map[string]any{}, &status); err != nil {
		t.Fatal(err)
	}
	counts := status.Counts
	if counts.Users != 2 || counts.Admins != 1 || counts.Workspaces != 1 || counts.SessionsStored != 1 || counts.SessionsTotal != 3 || counts.SessionsRunning != 0 || counts.Connections != 2 {
		t.Fatalf("counts: %+v", counts)
	}
	if len(status.Workspaces) != 1 || status.Workspaces[0].Name != "foo" || status.Workspaces[0].Owner != "bob" || status.Workspaces[0].Sessions != 1 {
		t.Fatalf("workspaces: %+v", status.Workspaces)
	}
	if status.Disk.Data == 0 || status.Disk.FilesystemSize == 0 || status.Service.Processes == 0 {
		t.Fatalf("resources: %+v %+v", status.Disk, status.Service)
	}
}

func adminSignIn(t *testing.T, client *http.Client, base, username, password string) int {
	t.Helper()
	first := "n=" + username + ",r=" + randomToken()
	var begin struct{ ID, Server string }
	response := adminPostJSON(t, client, base+"/admin/api/auth/begin", map[string]string{"username": username, "first": first}, &begin)
	if response != http.StatusOK {
		return response
	}
	final, expected, err := clientProof(password, first, begin.Server)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Server string }
	code := adminPostJSON(t, client, base+"/admin/api/auth/final", map[string]string{"id": begin.ID, "final": final}, &result)
	if code == http.StatusOK && result.Server != expected {
		t.Fatal("server signature mismatch")
	}
	return code
}

func adminPostJSON(t *testing.T, client *http.Client, address string, body, output any) int {
	t.Helper()
	data, _ := json.Marshal(body)
	response, err := client.Post(address, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	json.NewDecoder(response.Body).Decode(output)
	return response.StatusCode
}

func TestAdminDashboardSignInAndStatus(t *testing.T) {
	server, httpServer := adminFixture(t)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	page, err := client.Get(httpServer.URL + "/admin/")
	if err != nil || page.StatusCode != http.StatusOK || !strings.Contains(page.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("dashboard page: %v %v", page, err)
	}
	page.Body.Close()
	status, _ := client.Get(httpServer.URL + "/admin/api/status")
	if status.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous status: %d", status.StatusCode)
	}
	status.Body.Close()
	if code := adminSignIn(t, client, httpServer.URL, "root", "wrong-password-root"); code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", code)
	}
	if code := adminSignIn(t, client, httpServer.URL, "bob", "test-password-bob"); code != http.StatusForbidden {
		t.Fatalf("non-administrator sign-in: %d", code)
	}
	status, _ = client.Get(httpServer.URL + "/admin/api/status")
	if status.StatusCode != http.StatusUnauthorized {
		t.Fatalf("non-administrator status: %d", status.StatusCode)
	}
	status.Body.Close()
	if code := adminSignIn(t, client, httpServer.URL, "root", "test-password-root"); code != http.StatusOK {
		t.Fatalf("administrator sign-in: %d", code)
	}
	status, err = client.Get(httpServer.URL + "/admin/api/status")
	if err != nil || status.StatusCode != http.StatusOK {
		t.Fatalf("administrator status: %v %v", status, err)
	}
	var view AdminStatus
	json.NewDecoder(status.Body).Decode(&view)
	status.Body.Close()
	if view.Counts.SessionsTotal != 3 || view.Counts.Users != 2 {
		t.Fatalf("dashboard counts: %+v", view.Counts)
	}
	cross, _ := http.NewRequest(http.MethodPost, httpServer.URL+"/admin/api/logout", strings.NewReader("{}"))
	cross.Header.Set("Content-Type", "application/json")
	cross.Header.Set("Origin", "https://attacker.example")
	response, _ := client.Do(cross)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin logout: %d", response.StatusCode)
	}
	response.Body.Close()
	// A credential change (new epoch) ends the dashboard session.
	if err = server.Store.Update(func(state *State) error {
		for id, user := range state.Users {
			if user.Name == "root" {
				user.Epoch++
				state.Users[id] = user
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	status, _ = client.Get(httpServer.URL + "/admin/api/status")
	if status.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status after credential change: %d", status.StatusCode)
	}
	status.Body.Close()
}

func TestDeletedSessionStaysDeletedAfterRestart(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "data")
	store, err := OpenStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Update(func(state *State) error {
		state.Sessions["gone"] = Session{ID: "gone", State: "created"}
		state.Sessions["kept"] = Session{ID: "kept", State: "created"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = store.Update(func(state *State) error {
		delete(state.Sessions, "gone")
		state.DeletedSessions++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = OpenStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	state := store.Snapshot()
	if _, exists := state.Sessions["gone"]; exists || len(state.Sessions) != 1 || state.DeletedSessions != 1 {
		t.Fatalf("replayed sessions: %v deleted %d", state.Sessions, state.DeletedSessions)
	}
}

func TestAdminSessionTitleIsFirstPrompt(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session := Session{ID: "titled", Workspace: "w"}
	metrics := newAdminMetrics()
	if title := metrics.title(store, session); title != "" {
		t.Fatalf("title before any prompt: %q", title)
	}
	store.AppendEvent(session, "session.ready", map[string]string{"native_id": "n"})
	store.AppendEvent(session, "turn.started", map[string]any{"turn": "t1", "item": map[string]any{"kind": "user", "text": "\n  Fix the\tlogin   bug\nwith details"}})
	store.AppendEvent(session, "turn.started", map[string]any{"turn": "t2", "item": map[string]any{"kind": "user", "text": "second prompt"}})
	if title := metrics.title(store, session); title != "Fix the login bug" {
		t.Fatalf("title: %q", title)
	}
	long := oneLineTitle(strings.Repeat("界", 200))
	if runes := []rune(long); len(runes) != adminTitleRunes || !strings.HasSuffix(long, "…") {
		t.Fatalf("long title: %d runes", len(runes))
	}
}
