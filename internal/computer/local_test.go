package computer

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalBrowserBoundary(t *testing.T) {
	handler := localHandler(http.DefaultTransport)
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
		request := httptest.NewRequest("GET", "http://"+DesktopAddress+test.path, nil)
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
