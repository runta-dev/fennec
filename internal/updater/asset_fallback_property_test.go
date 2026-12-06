package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// When the preferred download URLs answer with permanent HTTP errors, the
// first URL in the list that serves the archive provides the verified file
// and no later URL is requested.
func TestPropertyAssetDownloadsFallBackToTheFirstWorkingURL(t *testing.T) {
	proptest.Run(t, 80, func(t *testing.T, r *rand.Rand) {
		payload := []byte(proptest.Text(r, 1+r.Intn(256)))
		sum := sha256.Sum256(payload)
		urls := make([]string, 1+r.Intn(4))
		for i := range urls {
			urls[i] = fmt.Sprintf("https://mirror%d.example/%s.zip", i, proptest.Word(r, 6))
		}
		good := r.Intn(len(urls))
		fallbacks := append([]string{}, urls[1:]...)
		if r.Intn(2) == 0 {
			fallbacks = append(fallbacks, "", " ", urls[0])
		}
		requested := map[string]int{}
		transport := feedTransport(func(request *http.Request) (*http.Response, error) {
			url := request.URL.String()
			requested[url]++
			status, body := proptest.Pick(r, 403, 404, 410), []byte("missing")
			if url == urls[good] {
				status, body = 200, payload
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: request}, nil
		})
		dest := filepath.Join(t.TempDir(), "app.zip")
		asset := Asset{Name: "app.zip", URL: urls[0], FallbackURLs: fallbacks, Size: int64(len(payload)), SHA256: hex.EncodeToString(sum[:])}
		if err := downloadVerifiedAsset(context.Background(), transport, asset, dest, progressOptions{}); err != nil {
			t.Fatalf("working URL %d of %v: %v (requested %v)", good, urls, err, requested)
		}
		if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("downloaded %q, %v; want %q", got, err, payload)
		}
		for i, url := range urls {
			want := 0
			if i <= good {
				want = 1
			}
			if requested[url] != want {
				t.Fatalf("URL %d of %v (working %d) requested %d times", i, urls, good, requested[url])
			}
		}
	})
}
