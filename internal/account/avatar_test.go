package account

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestAvatarURLAcceptsOnlyHTTPS(t *testing.T) {
	for raw, want := range map[any]string{
		"https://lh3.googleusercontent.com/a/x=s96-c":       "https://lh3.googleusercontent.com/a/x=s96-c",
		"  https://avatars.githubusercontent.com/u/1?v=4  ": "https://avatars.githubusercontent.com/u/1?v=4",
		"":                         "",
		nil:                        "",
		"http://example.com/a.png": "",
		"file:///etc/passwd":       "",
		"https://":                 "",
		"not a url":                "",
		42:                         "",
	} {
		profile := map[string]any{}
		if raw != nil {
			profile["avatar_url"] = raw
		}
		if got := AvatarURL(profile); got != want {
			t.Errorf("AvatarURL(%#v) = %q, want %q", raw, got, want)
		}
	}
}

func TestProfileForwardsAvatarURLOnlyWhenRuntaHasOne(t *testing.T) {
	for name, tc := range map[string]struct {
		me   map[string]any
		want any
	}{
		"google":  {map[string]any{"user_id": "u", "avatar_url": "https://lh3.googleusercontent.com/a/x=s96-c"}, "https://lh3.googleusercontent.com/a/x=s96-c"},
		"null":    {map[string]any{"user_id": "u", "avatar_url": nil}, nil},
		"missing": {map[string]any{"user_id": "u"}, nil},
		"http":    {map[string]any{"user_id": "u", "avatar_url": "http://insecure/a.png"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{"data": tc.me})
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := New(ctx, &memoryCredentials{token: "private"}, server.URL)
			if err := m.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			profile, err := m.Profile(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got, found := profile["avatar_url"]
			if tc.want == nil && found {
				t.Fatalf("avatar_url = %v, want none", got)
			}
			if tc.want != nil && got != tc.want {
				t.Fatalf("avatar_url = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAvatarSourceURLAsksForARetinaSize(t *testing.T) {
	for raw, want := range map[string]string{
		"https://lh3.googleusercontent.com/a/ACg8=s96-c":   "https://lh3.googleusercontent.com/a/ACg8=s180-c",
		"https://lh3.googleusercontent.com/a/ACg8=s96":     "https://lh3.googleusercontent.com/a/ACg8=s180-c",
		"https://avatars.githubusercontent.com/u/7?v=4":    "https://avatars.githubusercontent.com/u/7?s=180&v=4",
		"https://cdn.example.com/me.png":                   "https://cdn.example.com/me.png",
		"https://lh3.googleusercontent.com/a/no-size-hint": "https://lh3.googleusercontent.com/a/no-size-hint",
	} {
		if got := avatarSourceURL(raw, 180); got != want {
			t.Errorf("avatarSourceURL(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := avatarSourceURL("https://lh3.googleusercontent.com/a/x=s96-c", 60); got != "https://lh3.googleusercontent.com/a/x=s128-c" {
		t.Errorf("small sizes still ask for 128: %q", got)
	}
}

func TestSquareAvatarCropsTheMiddle(t *testing.T) {
	// 30×10: red, green, blue thirds; the middle square is green.
	source := image.NewNRGBA(image.Rect(0, 0, 30, 10))
	for x := 0; x < 30; x++ {
		for y := 0; y < 10; y++ {
			source.Set(x, y, []color.NRGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}[x/10])
		}
	}
	out := SquareAvatar(source, 20)
	if out.Bounds().Dx() != 20 || out.Bounds().Dy() != 20 {
		t.Fatal(out.Bounds())
	}
	if c := out.NRGBAAt(10, 10); c.G < 200 || c.R > 50 || c.B > 50 {
		t.Fatalf("middle pixel %v, want green", c)
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAvatarFileFetchesOnceAndKeepsItOnDisk(t *testing.T) {
	var hits atomic.Int32
	body := pngBytes(t, 400, 300)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		w.Write(body)
	}))
	defer server.Close()
	dir := t.TempDir()
	ctx := context.Background()
	first, err := AvatarFile(ctx, server.Client(), dir, server.URL+"/a.png", 60)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(first)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(file)
	file.Close()
	if err != nil || decoded.Bounds().Dx() != 60 || decoded.Bounds().Dy() != 60 {
		t.Fatalf("cached file %v %v", decoded.Bounds(), err)
	}
	// A second launch (or the ten-minute profile read) reads the file only.
	again, err := AvatarFile(ctx, server.Client(), dir, server.URL+"/a.png", 60)
	if err != nil || again != first || hits.Load() != 1 {
		t.Fatalf("second call: %q %v, %d requests", again, err, hits.Load())
	}
	// Another size of the same picture is kept beside it (desktop + iPhone).
	big, err := AvatarFile(ctx, server.Client(), dir, server.URL+"/a.png", 150)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(first); err != nil {
		t.Fatal("other size removed", err)
	}
	// A new picture replaces the old one's files.
	if _, err = AvatarFile(ctx, server.Client(), dir, server.URL+"/b.png", 60); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{first, big} {
		if _, err = os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("old picture %s kept", filepath.Base(gone))
		}
	}
}

func TestAvatarFileFailsWithoutLeavingAFile(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"404":       func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) },
		"not image": func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>")) },
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(handler)
			defer server.Close()
			dir := t.TempDir()
			if _, err := AvatarFile(context.Background(), server.Client(), dir, server.URL+"/a.png", 60); err == nil {
				t.Fatal("want an error, so the client keeps the initials")
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Fatalf("left %d files", len(entries))
			}
		})
	}
	if _, err := AvatarFile(context.Background(), nil, t.TempDir(), "http://example.com/a.png", 60); err == nil {
		t.Fatal("http URL accepted")
	}
	if _, err := AvatarFile(context.Background(), nil, t.TempDir(), "https://example.com/a.png", 4096); err == nil {
		t.Fatal("huge size accepted")
	}
}
