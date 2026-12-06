package computer

import (
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"fennec/internal/proptest"
)

type localBridgeTransport func(*http.Request) (*http.Response, error)

func (f localBridgeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func localBridgeResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// A request to the Desktop bridge whose first path segment is not this run's
// endpoint token is refused with 403 and never reaches the cloud service.
func TestPropertyLocalBridgeRequiresEndpointToken(t *testing.T) {
	proptest.Run(t, 400, func(t *testing.T, r *rand.Rand) {
		address := fmt.Sprintf("127.0.0.1:%d", 1024+r.Intn(60000))
		token := proptest.Word(r, 26) + proptest.Word(r, 6)
		var calls atomic.Int32
		handler := localHandler(localBridgeTransport(func(*http.Request) (*http.Response, error) {
			calls.Add(1)
			return localBridgeResponse(http.StatusOK, `{"state":"active"}`), nil
		}), address, token)
		id := fmt.Sprintf("%032x", r.Uint64())
		route := proptest.Pick(r, "vnc?id="+id, "view-status?id="+id, "s/"+id, "client.js")
		provided := token
		valid := r.Intn(3) == 0
		if !valid {
			provided = proptest.Pick(r, "", proptest.Word(r, 32), token[:len(token)-1], token+proptest.Word(r, 2), strings.ToUpper(token)+"!", "s", "vnc")
		}
		request := httptest.NewRequest(http.MethodGet, "http://"+address+"/"+provided+"/"+route, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if valid {
			if response.Code != http.StatusOK {
				t.Fatalf("valid token, route %s: status %d", route, response.Code)
			}
			return
		}
		if response.Code != http.StatusForbidden || calls.Load() != 0 {
			t.Fatalf("token %q (want %q), route %s: status %d, %d upstream calls", provided, token, route, response.Code, calls.Load())
		}
	})
}

// The bridge answers /view-status like the cloud service does, except that
// a 404 from a service predating that path becomes active when its /status
// still reports the screen active.
func TestPropertyLocalViewStatusFallsBackToLegacyStatus(t *testing.T) {
	const address, token = "127.0.0.1:47000", "bridge-token"
	proptest.Run(t, 400, func(t *testing.T, r *rand.Rand) {
		viewMode := proptest.Pick(r, "active", "done", "missing", "error", "unreachable")
		legacyMode := proptest.Pick(r, "active", "failed", "missing", "garbled", "unreachable")
		viewBodies := map[string]string{"active": `{"state":"active"}` + "\n", "done": `{"state":"done"}` + "\n", "missing": "404 page not found\n", "error": "boom\n"}
		viewCodes := map[string]int{"active": 200, "done": 200, "missing": 404, "error": 500}
		handler := localHandler(localBridgeTransport(func(request *http.Request) (*http.Response, error) {
			mode := viewMode
			if request.URL.Path == "/status" {
				mode = legacyMode
				switch mode {
				case "active":
					return localBridgeResponse(200, `{"id":"x","project":"p","state":"active","message":3}`), nil
				case "failed":
					return localBridgeResponse(200, `{"state":"failed"}`), nil
				case "garbled":
					return localBridgeResponse(200, "not json"), nil
				case "missing":
					return localBridgeResponse(404, "404 page not found\n"), nil
				}
				return nil, errors.New("connection refused")
			}
			if request.URL.Path != "/view-status" {
				t.Errorf("unexpected upstream path %s", request.URL.Path)
			}
			if mode == "unreachable" {
				return nil, errors.New("connection refused")
			}
			return localBridgeResponse(viewCodes[mode], viewBodies[mode]), nil
		}), address, token)
		request := httptest.NewRequest(http.MethodGet, "http://"+address+"/"+token+"/view-status?id="+strings.Repeat("c", 32), nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		wantCode, wantBody := viewCodes[viewMode], viewBodies[viewMode]
		switch {
		case viewMode == "unreachable":
			wantCode, wantBody = http.StatusServiceUnavailable, ""
		case viewMode == "missing" && legacyMode == "active":
			wantCode, wantBody = http.StatusOK, `{"state":"active"}`+"\n"
		}
		if response.Code != wantCode || wantBody != "" && response.Body.String() != wantBody {
			t.Fatalf("view-status %s, status %s: got %d %q, want %d %q", viewMode, legacyMode, response.Code, response.Body.String(), wantCode, wantBody)
		}
	})
}
