package preview

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Every registered page snapshot, whatever its markup, starts with a content
// security policy that forbids network access, followed by the page; a page
// with no workspace files to embed is kept byte for byte.
func TestPropertyInlinedPagesStartWithNoNetworkPolicy(t *testing.T) {
	store, workspace := fixture(t)
	fragments := []string{
		`<meta http-equiv="Content-Security-Policy" content="default-src *">`, `<img src="missing.png">`,
		`<script src="https://example.com/x.js"></script>`, `<a href='#top'>`, `<html><head>`, `</body>`,
		`<link href="missing.css">`, `<base href="https://example.com/">`,
	}
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		var page strings.Builder
		for range r.Intn(8) {
			if r.Intn(2) == 0 {
				page.WriteString(proptest.Pick(r, fragments...))
			} else {
				page.WriteString(proptest.Text(r, 20))
			}
		}
		if err := os.WriteFile(filepath.Join(workspace, "index.html"), []byte(page.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		metadata, err := store.Register("amber-cedar", "index.html", "")
		if err != nil {
			t.Fatal(err)
		}
		file, _, err := store.Open("amber-cedar", metadata.Ref)
		if err != nil {
			t.Fatal(err)
		}
		out, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		end := bytes.IndexByte(out, '>')
		if end < 0 {
			t.Fatalf("no policy in %q", out)
		}
		policy := string(out[:end+1])
		if !strings.HasPrefix(policy, `<meta http-equiv="Content-Security-Policy"`) || !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "connect-src 'none'") {
			t.Fatalf("snapshot starts with %q", policy)
		}
		if rest := string(out[end+1:]); rest != page.String() {
			t.Fatalf("page after the policy is %q, want %q", rest, page.String())
		}
	})
}
