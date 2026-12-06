package magpieweb

import (
	"context"
	"encoding/json"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"fennec/internal/proptest"
)

// A provider call Magpie rejects with an error message fails with that
// message, whitespace-collapsed onto one line and bounded in length.
func TestPropertyProviderCallSurfacesMagpieRejection(t *testing.T) {
	var mu sync.Mutex
	var status int
	var body []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		code, data := status, body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		w.Write(data)
	}))
	defer upstream.Close()
	local := &Local{}
	defer local.Close()
	if _, err := local.URL(context.Background(), func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(upstream.URL, "http://"))
	}, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	proptest.Run(t, 150, func(t *testing.T, r *rand.Rand) {
		message := proptest.Word(r, 8) + proptest.Printable(r, 40) + proptest.Pick(r, "", strings.Repeat(proptest.Multibyte(r)+" ", r.Intn(300)))
		field := proptest.Pick(r, "error", "message")
		data, _ := json.Marshal(map[string]string{field: proptest.Pick(r, "", " ", "\n\t") + message})
		mu.Lock()
		status, body = proptest.Pick(r, 400, 401, 403, 404, 422, 500, 502), data
		mu.Unlock()
		_, err := local.Call(context.Background(), "POST", "/api/provider/"+proptest.Word(r, 6), json.RawMessage(`{}`))
		if err == nil {
			t.Fatalf("rejection %s=%q: no error", field, message)
		}
		got, oneLine := err.Error(), strings.Join(strings.Fields(message), " ")
		cut, ellipsis := strings.CutSuffix(got, "...")
		if len(oneLine) <= 400 && got != oneLine || len(oneLine) > 400 && (!ellipsis || cut == "" || len(cut) > 400 || !strings.HasPrefix(oneLine, cut)) {
			t.Fatalf("rejection %s=%q: got error %q", field, message, got)
		}
	})
}
