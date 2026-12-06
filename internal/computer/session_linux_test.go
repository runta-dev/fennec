package computer

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fennec/internal/board"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestValidateURL(t *testing.T) {
	for _, address := range []string{"file:///etc/passwd", "javascript:alert(1)", "https://user:password@example.com", "--no-sandbox", "https://"} {
		if ValidateURL(address) == nil {
			t.Fatalf("accepted %q", address)
		}
	}
	for _, address := range []string{"https://example.com/login", "http://127.0.0.1:1234/login"} {
		if err := ValidateURL(address); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCleanStaleProfileLocks(t *testing.T) {
	dir := t.TempDir()
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	// Stale lock pointing at a non-existent PID must be removed.
	lockPath := filepath.Join(dir, "SingletonLock")
	if err := os.Symlink(fmt.Sprintf("%s-999999", host), lockPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "DevToolsActivePort"), []byte("12345\n/devtools/browser/x"), 0600); err != nil {
		t.Fatal(err)
	}
	cleanStaleProfileLocks(dir)
	if _, err := os.Lstat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale SingletonLock to be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "DevToolsActivePort")); !os.IsNotExist(err) {
		t.Fatalf("expected stale DevToolsActivePort to be removed, err=%v", err)
	}

	// Live lock pointing at our own PID on this host must be preserved.
	if err := os.Symlink(fmt.Sprintf("%s-%d", host, os.Getpid()), lockPath); err != nil {
		t.Fatal(err)
	}
	cleanStaleProfileLocks(dir)
	if _, err := os.Lstat(lockPath); err != nil {
		t.Fatalf("expected live SingletonLock to be preserved, err=%v", err)
	}
}

func tempBrowserProfileDir(t *testing.T) string {
	t.Helper()
	account, uid, gid, err := browserAccount()
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(account.HomeDir, ".fennec-computer")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(base, uid, gid)
	}
	parent, err := os.MkdirTemp(base, "test-profile-")
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(parent, uid, gid)
	}
	t.Cleanup(func() { os.RemoveAll(parent) })
	return filepath.Join(parent, "profile")
}

func TestLivePrivateScreen(t *testing.T) {
	if os.Getenv("FENNEC_COMPUTER_LIVE") != "1" {
		t.Skip("requires installed cloud browser dependencies")
	}
	t.Setenv("FENNEC_COMPUTER_PROFILE", tempBrowserProfileDir(t))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	website := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/done" {
			if request.FormValue("user") != "demo" || request.FormValue("password") != "test" {
				http.Error(writer, "invalid input", 400)
				return
			}
			io.WriteString(writer, "Signed in")
			return
		}
		writer.Header().Set("Content-Type", "text/html")
		io.WriteString(writer, `<form action="/done"><input name="user" autofocus><input name="password" type="password"><button>Sign in</button></form>`)
	}))
	defer website.Close()
	session, err := Start(ctx, website.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close(); os.RemoveAll(session.Root) })
	connection, err := session.Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	deadline, _ := ctx.Deadline()
	connection.SetDeadline(deadline)
	read := func(size int) []byte {
		data := make([]byte, size)
		if _, err := io.ReadFull(connection, data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	write := func(data []byte) {
		if _, err := connection.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if string(read(12)) != "RFB 003.008\n" {
		t.Fatal("unexpected RFB version")
	}
	write([]byte("RFB 003.008\n"))
	types := read(int(read(1)[0]))
	if !strings.Contains(string(types), "\x01") {
		t.Fatal("missing private socket authentication type")
	}
	write([]byte{1})
	if binary.BigEndian.Uint32(read(4)) != 0 {
		t.Fatal("RFB authentication failed")
	}
	write([]byte{1})
	header := read(24)
	if binary.BigEndian.Uint16(header[:2]) != 1280 || binary.BigEndian.Uint16(header[2:4]) != 720 {
		t.Fatal("unexpected screen dimensions")
	}
	nameLength := binary.BigEndian.Uint32(header[20:24])
	if nameLength > 1024 {
		t.Fatal("invalid desktop name")
	}
	read(int(nameLength))
	write([]byte{3, 0, 0, 0, 0, 0, 5, 0, 2, 208})
	if read(1)[0] != 0 {
		t.Fatal("missing framebuffer update")
	}
	if !session.Running() {
		t.Fatal("browser or virtual screen exited")
	}
	keyEvent := func(value uint32, down byte) {
		write(binary.BigEndian.AppendUint32([]byte{4, down, 0, 0}, value))
	}
	key := func(value uint32) { keyEvent(value, 1); keyEvent(value, 0) }
	// Keys that arrive before Chromium has loaded the page and holds the
	// keyboard are dropped, and on a loaded CI host that takes longer than any
	// fixed sleep (FEN-635). Even once the page reports focus, the first keys
	// can still be lost, so probe the real input path: type until a key shows
	// up in the field, then clear it.
	waitUntil(t, ctx, session, `document.readyState == "complete" && document.activeElement && document.activeElement.name == "user"`)
	waitUntil(t, ctx, session, `window.outerHeight - window.innerHeight >= 60 && window.outerWidth <= screen.width && window.outerHeight <= screen.height`)
	keyEvent(0xffe3, 1)
	key('l')
	keyEvent(0xffe3, 0)
	waitUntil(t, ctx, session, `!document.hasFocus()`)
	for _, value := range website.URL + "/?addressbar=verified" {
		key(uint32(value))
	}
	key(0xff0d)
	waitUntil(t, ctx, session, `location.search === "?addressbar=verified" && document.readyState === "complete" && document.activeElement.name === "user"`)
	for _, field := range []string{"password", "user"} {
		var point [2]float64
		for _, page := range session.pages(ctx) {
			position := evaluate(ctx, page.WebSocket, `(()=>{const rect=document.querySelector('[name="`+field+`"]'), bounds=rect.getBoundingClientRect();return JSON.stringify([screenX+(outerWidth-innerWidth)/2+bounds.x+bounds.width/2,screenY+outerHeight-innerHeight+bounds.y+bounds.height/2])})()`)
			if text, ok := position.(string); ok {
				if err := json.Unmarshal([]byte(text), &point); err != nil {
					t.Fatal(err)
				}
			}
		}
		if point[0] <= 0 || point[1] <= 0 || point[0] >= 1280 || point[1] >= 720 {
			t.Fatalf("field is outside the framebuffer: %v", point)
		}
		for _, buttons := range []byte{1, 0} {
			event := binary.BigEndian.AppendUint16([]byte{5, buttons}, uint16(point[0]))
			write(binary.BigEndian.AppendUint16(event, uint16(point[1])))
		}
		waitUntil(t, ctx, session, `document.activeElement.name === "`+field+`"`)
	}
	for !evaluateTrue(ctx, session, `document.activeElement.value.length > 0`) {
		if ctx.Err() != nil {
			t.Fatalf("typed keys never reached the page; URLs: %v", session.URLs(context.Background()))
		}
		key('x')
		time.Sleep(250 * time.Millisecond)
	}
	time.Sleep(time.Second)
	keyEvent(0xffe3, 1)
	key('a')
	keyEvent(0xffe3, 0)
	key(0xff08)
	waitUntil(t, ctx, session, `document.activeElement.name == "user" && document.activeElement.value == ""`)
	for _, value := range "demo" {
		key(uint32(value))
	}
	key(0xff09)
	for _, value := range "test" {
		key(uint32(value))
	}
	key(0xff0d)
	loggedIn := false
	for ctx.Err() == nil {
		for _, address := range session.URLs(ctx) {
			if strings.Contains(address, "/done?user=demo&password=test") {
				loggedIn = true
			}
		}
		if loggedIn {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !loggedIn {
		t.Fatalf("RFB keyboard login failed; URLs: %v", session.URLs(context.Background()))
	}
	service, record, store := streamRecord(t, session.Root)
	record.Session = session
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		service.stream(writer, request, record)
	}))
	defer server.Close()
	viewer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	viewer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, data, err := viewer.ReadMessage(); err != nil || string(data) != "RFB 003.008\n" {
		t.Fatalf("missing live VNC handshake: %q %v", data, err)
	}
	form, err := store.PostForm(record.Project, "Continue", board.MessageForm{Kind: "task", Entry: &board.ActionEntry{ComputerMessage: record.Message}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(record.Project, form.ID, board.FormSubmission{Action: "done", Author: "tester"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := viewer.ReadMessage(); err == nil || isTimeout(err) {
		t.Fatalf("completed login kept streaming: %v", err)
	}
	if !session.Running() {
		t.Fatal("completing a screen stopped the shared browser")
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Dial(ctx); err == nil {
		t.Fatal("closed screen accepted a connection")
	}
}

func TestLivePersistentProfileAndSharedTabs(t *testing.T) {
	if os.Getenv("FENNEC_COMPUTER_LIVE") != "1" {
		t.Skip("requires installed cloud browser dependencies")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	t.Setenv("FENNEC_COMPUTER_PROFILE", tempBrowserProfileDir(t))

	website := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/login":
			http.SetCookie(writer, &http.Cookie{
				Name:     "fennec_session",
				Value:    "persisted",
				Path:     "/",
				MaxAge:   3600,
				HttpOnly: true,
			})
			http.Redirect(writer, request, "/me", http.StatusFound)
		case "/me":
			cookie, err := request.Cookie("fennec_session")
			if err != nil || cookie.Value != "persisted" {
				http.Redirect(writer, request, "/signed-out", http.StatusFound)
				return
			}
			writer.Header().Set("Content-Type", "text/html")
			io.WriteString(writer, `<div id="state">authenticated</div>`)
		default:
			writer.Header().Set("Content-Type", "text/html")
			io.WriteString(writer, `<div id="state">signed-out</div>`)
		}
	}))
	defer website.Close()

	// 1. Start browser, log in, verify second CDP tab shares session and closing tab keeps browser alive.
	first, err := Start(ctx, website.URL+"/login")
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, ctx, first, `document.getElementById("state") && document.getElementById("state").textContent == "authenticated"`)

	tabID, err := first.OpenTab(ctx, website.URL+"/me", false)
	if err != nil {
		first.Close()
		t.Fatalf("OpenTab failed: %v", err)
	}
	if err := first.CloseTab(ctx, tabID); err != nil {
		first.Close()
		t.Fatalf("CloseTab failed: %v", err)
	}
	if !first.Running() {
		t.Fatal("shared browser exited after closing a tab")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. Restart browser on the exact same profile; cookie must persist across restart.
	second, err := Start(ctx, website.URL+"/me")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	waitUntil(t, ctx, second, `document.getElementById("state") && document.getElementById("state").textContent == "authenticated"`)
}

// waitUntil polls the browser's page through DevTools until expression is true.
func waitUntil(t *testing.T, ctx context.Context, session *Session, expression string) {
	t.Helper()
	for !evaluateTrue(ctx, session, expression) {
		if ctx.Err() != nil {
			t.Fatalf("page never satisfied %s; URLs: %v", expression, session.URLs(context.Background()))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// evaluateTrue reports whether expression is true in any of the browser's pages.
func evaluateTrue(ctx context.Context, session *Session, expression string) bool {
	for _, page := range session.pages(ctx) {
		if page.WebSocket != "" && evaluate(ctx, page.WebSocket, expression) == true {
			return true
		}
	}
	return false
}

func evaluate(ctx context.Context, address, expression string) any {
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	connection, _, err := dialer.DialContext(ctx, address, nil)
	if err != nil {
		return nil
	}
	defer connection.Close()
	connection.SetReadDeadline(time.Now().Add(2 * time.Second))
	request := map[string]any{"id": 1, "method": "Runtime.evaluate", "params": map[string]any{"expression": expression, "returnByValue": true}}
	if connection.WriteJSON(request) != nil {
		return nil
	}
	for {
		var reply struct {
			ID     int `json:"id"`
			Result struct {
				Result struct {
					Value any `json:"value"`
				} `json:"result"`
			} `json:"result"`
		}
		if connection.ReadJSON(&reply) != nil {
			return nil
		}
		if reply.ID == 1 {
			return reply.Result.Result.Value
		}
	}
}

func TestSurplusBlankTabsKeepsAtMostOneBlank(t *testing.T) {
	blank := func(id string) devtoolsPage { return devtoolsPage{ID: id, Type: "page", URL: "about:blank"} }
	site := func(id string) devtoolsPage {
		return devtoolsPage{ID: id, Type: "page", URL: "https://example.com/" + id}
	}
	cases := []struct {
		name  string
		pages []devtoolsPage
		keep  map[string]bool
		want  []string
	}{
		{"single blank stays", []devtoolsPage{blank("b1")}, nil, nil},
		{"restored blank plus launch blank", []devtoolsPage{site("a"), blank("b1"), site("c"), blank("b2")}, nil, []string{"b2"}},
		{"many blanks collapse to the first", []devtoolsPage{blank("b1"), blank("b2"), blank("b3"), site("a")}, nil, []string{"b2", "b3"}},
		{"kept blank counts as the one left", []devtoolsPage{blank("b1"), blank("b2")}, map[string]bool{"b2": true}, []string{"b1"}},
		{"non-blank tabs are never closed", []devtoolsPage{site("a"), site("b")}, nil, nil},
	}
	for _, tc := range cases {
		got := surplusBlankTabs(tc.pages, tc.keep)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: surplusBlankTabs = %v, want %v", tc.name, got, tc.want)
		}
	}
}
