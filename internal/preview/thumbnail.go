package preview

import (
	"bytes"
	"context"
	"html"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gen2brain/webp"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
)

// SandboxFile carries a small inline preview when the resident can generate
// one. The cloud never supplies a local path to open.
type SandboxFile struct {
	Metadata `json:"metadata"`
	WebP     []byte `json:"thumbnail,omitempty"`
	Text     string `json:"text,omitempty"`
}

const (
	thumbnailQuality = 50
	thumbnailWidth   = 640
	thumbnailHeight  = 400
)

var htmlTitle = regexp.MustCompile(`(?is)<title(?:\s[^>]*)?>([^<]{1,512})</title\s*>`)

// An image or text hover needs no original-file transfer. Generate the
// preview from the snapshot, not a second lookup of the path in the terminal.
func (s Store) thumbnail(session string, meta Metadata) SandboxFile {
	result := SandboxFile{Metadata: meta}
	if meta.Kind != "image" && !strings.HasPrefix(meta.MIME, "text/") {
		return result
	}
	file, _, err := s.Open(session, meta.Ref)
	if err != nil {
		return result
	}
	defer file.Close()
	switch meta.Kind {
	case "image":
		result.WebP = imageThumbnail(file)
	case "web":
		if title := htmlTitle.FindStringSubmatch(excerpt(file, 64<<10)); title != nil {
			result.Text = strings.Join(strings.Fields(html.UnescapeString(title[1])), " ")
		}
	default:
		result.Text = excerpt(file, 2048)
	}
	return result
}

func excerpt(file io.Reader, limit int64) string {
	data, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return ""
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) && r != utf8.RuneError {
			return r
		}
		return -1
	}, string(data)))
}

func imageThumbnail(file io.ReadSeeker) []byte {
	config, _, err := image.DecodeConfig(file)
	if err != nil || config.Height < 1 || config.Width < 1 || config.Width > (20<<20)/config.Height {
		return nil
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	src, _, err := image.Decode(file)
	if err != nil {
		return nil
	}
	ratio := min(1.0, thumbnailWidth/float64(config.Width), thumbnailHeight/float64(config.Height))
	dst := image.NewNRGBA(image.Rect(0, 0, max(1, int(float64(config.Width)*ratio)), max(1, int(float64(config.Height)*ratio))))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	if webp.Encode(&buf, dst, webp.Options{Quality: thumbnailQuality, Method: 2}) != nil {
		return nil
	}
	return buf.Bytes()
}

// QuickLook renders only small, verified documents. A large download or a
// missing generator still leaves the title and size available to the user.
func QuickLook(ctx context.Context, state CachedPreview) []byte {
	meta := state.Metadata
	if !state.Ready || meta.Size > 8<<20 || (meta.Kind != "web" && meta.Kind != "video" && meta.MIME != "application/pdf") {
		return nil
	}
	return quickLook(ctx, state.Path)
}

// Quick Look runs out of process. HTML snapshots already have a restrictive
// content policy; disable scripts as well while generating the thumbnail.
func quickLook(ctx context.Context, path string) []byte {
	if runtime.GOOS != "darwin" {
		return nil
	}
	dir, err := os.MkdirTemp("", "fennec-quicklook-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	if isPage(path) {
		page, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		policy := []byte(`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline' data:; img-src data:; font-src data:">`)
		path = filepath.Join(dir, "preview.html")
		if os.WriteFile(path, append(policy, page...), 0600) != nil {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if exec.CommandContext(ctx, "/usr/bin/qlmanage", "-t", "-s", "640", "-o", dir, path).Run() != nil {
		return nil
	}
	file, err := os.Open(filepath.Join(dir, filepath.Base(path)+".png"))
	if err != nil {
		return nil
	}
	defer file.Close()
	return imageThumbnail(file)
}
