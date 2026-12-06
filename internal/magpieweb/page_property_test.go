package magpieweb

import (
	"bytes"
	"context"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// The panel proxy forwards Magpie's own caching for static assets unchanged,
// forbids caching of API responses and of the injected root page.
func TestPropertyPanelProxyPreservesAssetCaching(t *testing.T) {
	propertyCacheControls := []string{"", "max-age=31536000, immutable", "public, max-age=600", "no-cache", "private"}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index, _ := strconv.Atoi(r.URL.Query().Get("cc"))
		if cc := propertyCacheControls[index]; cc != "" {
			w.Header().Set("Cache-Control", cc)
		}
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, "<html><head><script src=\"/app.js\"></script></head><body>"+r.URL.Query().Get("body")+"</body></html>")
			return
		}
		io.WriteString(w, r.URL.Path)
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
	if resp, err := client.Get(link); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	origin, _ := url.Parse(link)
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		index := r.Intn(len(propertyCacheControls))
		kind := r.Intn(3)
		path := proptest.Pick(r, "/assets/", "/static/", "/", "/_app/") + proptest.Word(r, 10) + proptest.Pick(r, ".js", ".css", ".woff2", "")
		switch kind {
		case 1:
			path = "/api/" + proptest.Word(r, 10)
		case 2:
			path = "/"
		}
		body := proptest.Word(r, 16)
		target := *origin
		target.Path = path
		target.RawQuery = url.Values{"cc": {strconv.Itoa(index)}, "body": {body}}.Encode()
		resp, err := client.Get(target.String())
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		got := resp.Header.Values("Cache-Control")
		var want []string
		switch {
		case kind == 1 || kind == 2:
			want = []string{"no-store"}
		case propertyCacheControls[index] != "":
			want = []string{propertyCacheControls[index]}
		}
		if resp.StatusCode != http.StatusOK || !slices.Equal(got, want) {
			t.Fatalf("GET %s: status %d Cache-Control %q, want %q", path, resp.StatusCode, got, want)
		}
		if kind == 2 && (bytes.Count(data, panelLoading) != 1 || !bytes.Contains(data, []byte("<body>"+body+"</body>"))) {
			t.Fatalf("root page lost the loading screen or its body: %q", data)
		}
	})
}
