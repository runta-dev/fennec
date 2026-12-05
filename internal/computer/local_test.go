package computer

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalBrowserBoundary(t *testing.T) {
	const DesktopAddress = "127.0.0.1:54321"
	handler := localHandler(http.DefaultTransport, DesktopAddress, "test-token")
	for _, test := range []struct {
		path, host, origin, site string
		status                   int
	}{
		{"/s/0123456789abcdef0123456789abcdef", DesktopAddress, "", "none", 200},
		{"/s/0123456789abcdef0123456789abcdef", "attacker.example", "", "", 403},
		{"/vnc?id=0123456789abcdef0123456789abcdef", DesktopAddress, "https://attacker.example", "", 403},
		{"/s/0123456789abcdef0123456789abcdef", DesktopAddress, "", "cross-site", 403},
		{"/s/../../etc/passwd", DesktopAddress, "", "", 404},
		{"/sessions", DesktopAddress, "", "", 404},
		{"/done?id=0123456789abcdef0123456789abcdef", DesktopAddress, "", "", 404},
	} {
		request := httptest.NewRequest("GET", "http://"+DesktopAddress+"/test-token"+test.path, nil)
		request.Host = test.host
		request.Header.Set("Origin", test.origin)
		request.Header.Set("Sec-Fetch-Site", test.site)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.status {
			t.Fatalf("%s: got %d, want %d", test.path, response.Code, test.status)
		}
	}
}

// FEN-987: a cloud service older than /view-status answers it 404 for a live
// screen; the bridge falls back to /status so the page does not end.
func TestLocalViewStatusOlderService(t *testing.T) {
	const DesktopAddress = "127.0.0.1:54321"
	const live, gone = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"
	for _, test := range []struct {
		name    string
		service http.HandlerFunc
		id      string
		status  int
		body    string
	}{
		{"older service, live screen", func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/status" && request.URL.Query().Get("id") == live {
				io.WriteString(writer, `{"id":"`+live+`","state":"active"}`)
				return
			}
			http.NotFound(writer, request)
		}, live, 200, `{"state":"active"}`},
		{"older service, ended screen", func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/status" {
				io.WriteString(writer, `{"state":"done"}`)
				return
			}
			http.NotFound(writer, request)
		}, live, 404, ""},
		{"current service, unknown screen", func(writer http.ResponseWriter, request *http.Request) {
			http.NotFound(writer, request)
		}, gone, 404, ""},
		{"current service, idle screen", func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path != "/view-status" {
				t.Errorf("unexpected fallback to %s", request.URL.Path)
			}
			io.WriteString(writer, `{"state":"idle"}`)
		}, live, 200, `{"state":"idle"}`},
	} {
		upstream := httptest.NewServer(test.service)
		transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
		}}
		request := httptest.NewRequest("GET", "http://"+DesktopAddress+"/test-token/view-status?id="+test.id, nil)
		request.Host = DesktopAddress
		response := httptest.NewRecorder()
		localHandler(transport, DesktopAddress, "test-token").ServeHTTP(response, request)
		upstream.Close()
		if response.Code != test.status || (test.body != "" && strings.TrimSpace(response.Body.String()) != test.body) {
			t.Fatalf("%s: got %d %q, want %d %q", test.name, response.Code, response.Body.String(), test.status, test.body)
		}
	}
}

func startLocalUser(t *testing.T, home, identity string) (string, func()) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/vnc" || request.Header.Get("Origin") != "" || request.Header.Get("Cookie") != "" {
			t.Errorf("unexpected upstream request: %s", request.URL.Path)
		}
		io.WriteString(writer, identity)
	}))
	t.Cleanup(upstream.Close)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- ServeLocal(ctx, home, func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
		})
	}()
	stop := func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("server: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	}
	t.Cleanup(cancel)
	path := filepath.Join(home, ".config/fennec/ipc/computer.endpoint")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("endpoint must be private")
			}
			return string(data), stop
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("endpoint was not published")
	return "", stop
}

func TestLocalConcurrentUsers(t *testing.T) {
	homeA, homeB := t.TempDir(), t.TempDir()
	endpointA, stopA := startLocalUser(t, homeA, "user-a")
	endpointB, stopB := startLocalUser(t, homeB, "user-b")
	defer stopB()
	addressA, _ := url.Parse(endpointA)
	addressB, _ := url.Parse(endpointB)
	if addressA.Host == addressB.Host || addressA.Path == addressB.Path {
		t.Fatal("users share a port or capability")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	check := func(endpoint string, status int, body string) {
		t.Helper()
		response, err := client.Get(endpoint)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != status || !strings.Contains(string(data), body) {
			t.Fatalf("unexpected response: status=%d body=%q error=%v", response.StatusCode, data, err)
		}
	}
	const session = "0123456789abcdef0123456789abcdef"
	for range 3 {
		check(endpointA+"/vnc?id="+session, 200, "user-a")
		check(endpointB+"/vnc?id="+session, 200, "user-b")
	}
	check(endpointA+"/s/"+session, 200, `src="../client.js"`)
	check(endpointB+"/client.js", 200, "")
	check("http://"+addressB.Host+addressA.Path+"/vnc?id="+session, 403, "access denied")
	check("http://"+addressA.Host+addressB.Path+"/s/"+session, 403, "access denied")
	check("http://"+addressA.Host+"/client.js", 403, "access denied")
	stopA()
	if _, err := os.Stat(filepath.Join(homeA, ".config/fennec/ipc/computer.endpoint")); !os.IsNotExist(err) {
		t.Fatal("stopped server left an endpoint")
	}
	endpointRestarted, stopRestarted := startLocalUser(t, homeA, "user-a-restarted")
	defer stopRestarted()
	if endpointRestarted == endpointA {
		t.Fatal("restart reused capability")
	}
	check(endpointRestarted+"/vnc?id="+session, 200, "user-a-restarted")
	check(endpointB+"/vnc?id="+session, 200, "user-b")
}

func TestLocalOldServerCannotRemoveReplacementEndpoint(t *testing.T) {
	home := t.TempDir()
	_, stop := startLocalUser(t, home, "old")
	path := filepath.Join(home, ".config/fennec/ipc/computer.endpoint")
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	stop()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "replacement" {
		t.Fatal("old server removed replacement endpoint")
	}
}
