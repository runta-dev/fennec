package cli

import (
	"fennec/internal/fenbaselink"
	"testing"
)

func TestAdminDashboardDirectURL(t *testing.T) {
	for _, tc := range []struct {
		uri      string
		insecure bool
		want     string
	}{
		{"fennec://owner:secret@example.com/default", false, "https://example.com:7443/admin/"},
		{"fennec://owner:secret@127.0.0.1:7443/default", true, "http://127.0.0.1:7443/admin/"},
	} {
		got, err := adminDashboardURL(fenbaselink.Settings{URI: tc.uri, InsecureLoopback: tc.insecure})
		if err != nil || got != tc.want {
			t.Fatalf("got %q, %v; want %q", got, err, tc.want)
		}
	}
}
