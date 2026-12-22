package preview

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/webp"

	"fennec/internal/sessionid"
)

// A Codex sandbox link names an artifact on the cloud computer. Never interpret
// it as a path on the client or accept an arbitrary filesystem root from a TUI.
func (s Store) sandbox(mount, session, path string) (Metadata, error) {
	if !sessionid.Valid(session) || len(path) > 4096 || !utf8.ValidString(path) ||
		strings.Contains(path, "\\") || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return Metadata{}, ErrInvalid
	}
	relative, artifact := strings.CutPrefix(path, "/mnt/data/")
	if !artifact {
		var ok bool
		relative, ok = strings.CutPrefix(path, filepath.Join(s.Home, ".fen", session)+"/")
		if !ok {
			return Metadata{}, ErrInvalid
		}
	}
	if !fs.ValidPath(relative) || relative == "." || !validName(filepath.Base(relative)) {
		return Metadata{}, ErrInvalid
	}
	var root *os.Root
	var err error
	if artifact {
		parent, err := os.OpenRoot(mount)
		if err != nil {
			return Metadata{}, err
		}
		defer parent.Close()
		root, err = openDirectory(parent, "data")
		if err != nil {
			return Metadata{}, err
		}
	} else {
		root, err = s.workspace(session)
		if err != nil {
			return Metadata{}, err
		}
	}
	defer root.Close()
	return s.registerIn(root, session, relative, "")
}

// ResolveSandbox takes a fresh snapshot. Its content-addressed ref lets a click
// promote a hover download while detecting files regenerated at the same URL.
func (c *Cache) ResolveSandbox(ctx context.Context, session, path string, thumbnail bool) (SandboxFile, error) {
	if !sessionid.Valid(session) || !strings.HasPrefix(path, "/") || len(path) > 4096 {
		return SandboxFile{}, ErrInvalid
	}
	client, closeClient, err := c.Client(ctx)
	if err != nil {
		return SandboxFile{}, err
	}
	defer closeClient()
	body, _ := json.Marshal(map[string]any{"path": path, "thumbnail": thumbnail})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://preview.fennec/v1/sessions/"+session+"/sandbox", bytes.NewReader(body))
	if err != nil {
		return SandboxFile{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return SandboxFile{}, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusRequestEntityTooLarge {
		return SandboxFile{}, ErrTooLarge
	}
	var result SandboxFile
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&result) != nil ||
		!RefPattern.MatchString(result.Ref) || !validCacheMetadata(result.Metadata, result.Ref) || result.Name != filepath.Base(path) {
		return SandboxFile{}, ErrInvalid
	}
	if len(result.Text) > 2048 {
		return SandboxFile{}, ErrInvalid
	}
	if len(result.WebP) != 0 {
		config, err := webp.DecodeConfig(bytes.NewReader(result.WebP))
		if err != nil || config.Width > thumbnailWidth || config.Height > thumbnailHeight {
			return SandboxFile{}, ErrInvalid
		}
	}
	return result, nil
}
