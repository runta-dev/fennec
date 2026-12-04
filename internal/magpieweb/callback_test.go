package magpieweb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCallbackThroughPanel(t *testing.T) {
	authorization := "https://auth.openai.com/oauth/authorize?" + url.Values{"redirect_uri": {"http://localhost:1455/auth/callback"}, "state": {"test-state"}}.Encode()
	completed := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/signin":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"id": "flow-id", "url": authorization, "state": "waiting"})
		case "/api/signin/flow-id/callback":
			var body struct{ URL string }
			json.NewDecoder(r.Body).Decode(&body)
			if r.Method != "POST" || body.URL != "http://localhost:1455/auth/callback?code=fake&state=test-state" {
				t.Errorf("unexpected callback request")
			}
			completed = true
			w.WriteHeader(204)
		}
	}))
	defer upstream.Close()
	local := &Local{}
	defer local.Close()
	link, err := local.URL(context.Background(), func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	}, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	r, err := client.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	base, _ := url.Parse(link)
	base.RawQuery = ""
	base.Path = "/api/signin"
	r, err = client.Post(base.String(), "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, r.Body)
	r.Body.Close()
	// Simulate the cross-site redirect, without the panel's Strict cookie.
	base.Path = "/auth/callback"
	base.RawQuery = "code=fake&state=wrong"
	r, err = http.Get(base.String())
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 403 || completed {
		t.Fatal("unknown state accepted")
	}
	base.RawQuery = "code=fake&state=test-state"
	recorder := httptest.NewRecorder()
	local.callback.redirect(recorder, httptest.NewRequest("GET", "http://localhost:1455/auth/callback?"+base.RawQuery, nil))
	if recorder.Code != 303 || recorder.Header().Get("Location") != base.String() {
		t.Fatal("callback did not redirect to proxy")
	}
	r, err = http.Get(base.String())
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 200 || !completed {
		t.Fatal(fmt.Sprintf("callback failed: %d", r.StatusCode))
	}
	r, err = http.Get(base.String())
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 403 {
		t.Fatal("replayed callback accepted")
	}
}

func freeLoopbackPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(ln.Addr().String())
	ln.Close()
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestCallbackThroughPanelClaude(t *testing.T) {
	port := freeLoopbackPort(t)
	authorization := "https://claude.com/cai/oauth/authorize?code=true&" + url.Values{
		"redirect_uri": {"http://localhost:" + port + "/callback"},
		"state":        {"claude-state"},
	}.Encode()
	var gotURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/signin":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"id":            "claude-flow",
				"url":           authorization,
				"state":         "waiting",
				"pasteCallback": true,
			})
		case "/api/signin/claude-flow/callback":
			var body struct{ URL string }
			json.NewDecoder(r.Body).Decode(&body)
			gotURL = body.URL
			w.WriteHeader(204)
		}
	}))
	defer upstream.Close()
	local := &Local{}
	defer local.Close()
	if _, err := local.URL(context.Background(), func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	}, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Call(context.Background(), "POST", "/api/signin", json.RawMessage(`{"agent":"claude","linkOnly":true}`)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://127.0.0.1:" + port + "/callback?code=the-code&state=claude-state")
	if err != nil {
		t.Fatalf("claude loopback callback failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	want := "http://localhost:" + port + "/callback?code=the-code&state=claude-state"
	if gotURL != want {
		t.Fatalf("callback URL = %q, want %q", gotURL, want)
	}
	local.callback.mu.Lock()
	remaining := len(local.callback.listeners)
	local.callback.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected listener to close after completion, got %d", remaining)
	}
}

func TestCallbackCancelClosesListener(t *testing.T) {
	port := freeLoopbackPort(t)
	authorization := "https://accounts.google.com/o/oauth2/v2/auth?" + url.Values{
		"redirect_uri": {"http://127.0.0.1:" + port + "/oauth-callback"},
		"state":        {"google-state"},
	}.Encode()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/signin":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"id":    "google-flow",
				"url":   authorization,
				"state": "waiting",
			})
		case "/api/signin/google-flow/cancel":
			w.WriteHeader(204)
		}
	}))
	defer upstream.Close()
	local := &Local{}
	defer local.Close()
	if _, err := local.URL(context.Background(), func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	}, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Call(context.Background(), "POST", "/api/signin", json.RawMessage(`{"agent":"gemini"}`)); err != nil {
		t.Fatal(err)
	}
	local.callback.mu.Lock()
	active := len(local.callback.listeners)
	local.callback.mu.Unlock()
	if active != 1 {
		t.Fatalf("expected 1 active listener, got %d", active)
	}
	if _, err := local.Call(context.Background(), "POST", "/api/signin/google-flow/cancel", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	local.callback.mu.Lock()
	active = len(local.callback.listeners)
	local.callback.mu.Unlock()
	if active != 0 {
		t.Fatalf("expected listener to close on cancel, got %d", active)
	}
}

func TestCallbackPortOnlyPlugin(t *testing.T) {
	port := freeLoopbackPort(t)
	authorization := "https://zed.dev/native_app_signin?native_app_port=" + port
	var gotURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/plugin-signin":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"id":            "zed-flow",
				"url":           authorization,
				"state":         "waiting",
				"pasteCallback": true,
			})
		case "/api/signin/zed-flow/callback":
			var body struct{ URL string }
			json.NewDecoder(r.Body).Decode(&body)
			gotURL = body.URL
			w.WriteHeader(204)
		}
	}))
	defer upstream.Close()
	local := &Local{}
	defer local.Close()
	if _, err := local.URL(context.Background(), func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	}, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Call(context.Background(), "POST", "/api/plugin-signin", json.RawMessage(`{"provider":"zed","method":0}`)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://127.0.0.1:" + port + "/native?access_token=abc")
	if err != nil {
		t.Fatalf("plugin loopback callback failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	want := "http://127.0.0.1:" + port + "/native?access_token=abc"
	if gotURL != want {
		t.Fatalf("callback URL = %q, want %q", gotURL, want)
	}
}

func TestCallbackIgnoresNonLoopbackAndPasteKey(t *testing.T) {
	if _, ok := parseCallbackTarget("https://claude.com/cai/oauth/authorize?redirect_uri=https%3A%2F%2Fplatform.claude.com%2Foauth%2Fcode%2Fcallback&state=st"); ok {
		t.Fatal("non-loopback redirect_uri should not be bridged")
	}
	if _, ok := parseCallbackTarget("https://github.com/login/device"); ok {
		t.Fatal("device URL should not be bridged")
	}
	port := freeLoopbackPort(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id":       "cmd-flow",
			"url":      "https://studio.commandcode.ai/auth?callback=http%3A%2F%2Flocalhost%3A" + port + "%2Fcb",
			"state":    "waiting",
			"pasteKey": true,
		})
	}))
	defer upstream.Close()
	local := &Local{}
	defer local.Close()
	if _, err := local.URL(context.Background(), func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	}, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Call(context.Background(), "POST", "/api/plugin-signin", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	local.callback.mu.Lock()
	active := len(local.callback.listeners)
	local.callback.mu.Unlock()
	if active != 0 {
		t.Fatalf("pasteKey flow should not bind local port, got %d listeners", active)
	}
}

func TestLocalCallSurfacesMagpieError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":"invalid API key"}`)
	}))
	defer upstream.Close()
	local := &Local{}
	defer local.Close()
	if _, err := local.URL(context.Background(), func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	}, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	_, err := local.Call(context.Background(), "POST", "/api/provider/save", json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "invalid API key") {
		t.Fatalf("expected Magpie error message, got %v", err)
	}
}

func TestCallbackSurfacesOAuthPolicyError(t *testing.T) {
	port := freeLoopbackPort(t)
	authorization := "https://auth.openai.com/oauth/authorize?" + url.Values{
		"redirect_uri": {"http://localhost:" + port + "/auth/callback"},
		"state":        {"codex-policy-state"},
	}.Encode()
	const policyMsg = "Your organization restricts access to this open-source app (3p_delegated_access_policy_denied)."
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/signin":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"id":            "codex-policy-flow",
				"url":           authorization,
				"state":         "waiting",
				"pasteCallback": true,
			})
		case "/api/signin/codex-policy-flow/callback":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": policyMsg})
		}
	}))
	defer upstream.Close()
	local := &Local{}
	defer local.Close()
	if _, err := local.URL(context.Background(), func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	}, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Call(context.Background(), "POST", "/api/signin", json.RawMessage(`{"agent":"codex"}`)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://127.0.0.1:" + port + "/auth/callback?error=3p_delegated_access_policy_denied&error_description=" + url.QueryEscape(policyMsg) + "&state=codex-policy-state")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 400 || !strings.Contains(string(body), "3p_delegated_access_policy_denied") {
		t.Fatalf("expected verbatim OAuth policy error, got %d %q", resp.StatusCode, string(body))
	}
}
