package magpieweb

import (
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"fennec/internal/proptest"
)

// A waiting cloud sign-in whose authorization URL names an unprivileged
// loopback callback, directly or one URL deep, is bridged from the Mac's
// loopback port to the cloud with the vendor's exact callback URL, once; any
// other callback opens no port.
func TestPropertyCallbackBridgeRoundTripsLoopbackQuery(t *testing.T) {
	var mu sync.Mutex
	var flowID, authorization string
	var received []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/api/signin":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"id": flowID, "url": authorization, "state": "waiting"})
		case r.URL.Path == "/api/signin/"+flowID+"/callback":
			var body struct{ URL string }
			json.NewDecoder(r.Body).Decode(&body)
			received = append(received, body.URL)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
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
	panel := &http.Client{Jar: jar}
	if resp, err := panel.Get(link); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	base, _ := url.Parse(link)
	base.RawQuery = ""
	base.Path = "/api/signin"
	browser := &http.Client{}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		noise := func(q url.Values) {
			for i := r.Intn(4); i > 0; i-- {
				q.Add(proptest.Pick(r, "scope", "client_id", "response_type", "code_challenge", "prompt", "x"+proptest.Word(r, 6)), proptest.Word(r, 10))
			}
		}
		port := freeLoopbackPort(t)
		host := proptest.Pick(r, "localhost", "127.0.0.1", "[::1]", "LOCALHOST")
		path := ""
		for i := r.Intn(3); i > 0; i-- {
			path += "/" + proptest.Word(r, 8)
		}
		callback := "http://" + host + ":" + port + path
		bridged := r.Intn(4) != 0
		if !bridged {
			callback = proptest.Pick(r, "http://"+strings.ToLower(proptest.Word(r, 8))+".example:"+port+path, "https://"+host+":"+port+path)
		}
		state := ""
		if r.Intn(4) != 0 {
			state = proptest.Word(r, 24)
		}
		inner := url.Values{}
		inner.Set(proptest.Pick(r, "redirect_uri", "auth_callback_url", "callback", "return_to", "next"), callback)
		noise(inner)
		nested := r.Intn(3) == 0
		stateInner := !nested || r.Intn(2) == 0
		if state != "" && stateInner {
			inner.Set("state", state)
		}
		vendor := "https://" + strings.ToLower(proptest.Word(r, 10)) + ".example/oauth/authorize?" + inner.Encode()
		if nested {
			outer := url.Values{}
			outer.Set(proptest.Pick(r, "continue", "next", "u"), vendor)
			noise(outer)
			if state != "" && !stateInner {
				outer.Set("state", state)
			}
			vendor = "https://" + strings.ToLower(proptest.Word(r, 10)) + ".example/login?" + outer.Encode()
		}
		mu.Lock()
		flowID = "flow-" + proptest.Word(r, 8)
		authorization = vendor
		received = nil
		mu.Unlock()
		resp, err := panel.Post(base.String(), "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if !bridged {
			if conn, err := net.Dial("tcp4", "127.0.0.1:"+port); err == nil {
				conn.Close()
				t.Fatalf("callback %q in %s opened port %s", callback, vendor, port)
			}
			return
		}
		query := url.Values{"code": {proptest.Printable(r, 24)}}
		if state != "" {
			query.Set("state", state)
		}
		noise(query)
		rawQuery := query.Encode()
		if path == "" {
			path = "/"
		}
		request, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+port+path+"?"+rawQuery, nil)
		request.Host = host + ":" + port
		resp, err = browser.Do(request)
		if err != nil {
			t.Fatalf("loopback callback for %s: %v", vendor, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		mu.Lock()
		got := append([]string(nil), received...)
		mu.Unlock()
		want := "http://" + host + ":" + port + path + "?" + rawQuery
		if resp.StatusCode != http.StatusOK || len(got) != 1 || got[0] != want {
			t.Fatalf("sign-in %s: callback status %d forwarded %q, want one %q", vendor, resp.StatusCode, got, want)
		}
		base.Path = "/auth/callback"
		base.RawQuery = rawQuery
		replay, err := http.Get(base.String())
		base.Path, base.RawQuery = "/api/signin", ""
		if err != nil {
			t.Fatal(err)
		}
		replay.Body.Close()
		if replay.StatusCode != http.StatusForbidden {
			t.Fatalf("replayed callback returned %d", replay.StatusCode)
		}
	})
}
