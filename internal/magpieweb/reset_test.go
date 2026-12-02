package magpieweb

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResetUsesPrivatePanelAndExactCreditOnce(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config/fennec")
	os.MkdirAll(dir, 0700)
	os.WriteFile(filepath.Join(dir, "gateway-enabled"), []byte("true"), 0600)
	var address string
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, port, _ := net.SplitHostPort(address)
		cookie, err := r.Cookie("magpie_web_" + port)
		if err != nil || cookie.Value != "private-key" {
			t.Error("missing private authentication")
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if r.Method != "POST" || r.URL.Path != "/api/usage/codex-reset" || body["provider"] != "codex" || body["user"] != "business" || body["credit"] != "credit-one" {
			t.Errorf("wrong reset: %s %s %+v", r.Method, r.URL.Path, body)
		}
		w.Write([]byte(`{"code":"reset","windows":1}`))
	}))
	defer upstream.Close()
	address = strings.TrimPrefix(upstream.URL, "http://")
	panel := &Cloud{address: address, key: "private-key"}
	code, err := panel.ResetCodex(context.Background(), home, "business", "credit-one")
	if err != nil || code != "reset" || calls != 1 {
		t.Fatalf("%s %v %d", code, err, calls)
	}
	if _, err = panel.ResetCodex(context.Background(), home, "business", ""); err == nil || calls != 1 {
		t.Fatal("unnamed credit sent")
	}
}
