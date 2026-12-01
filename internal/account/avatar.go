package account

// FEN-447: the account's profile picture. Runta `/v2/me` returns
// `avatar_url` (the Google or GitHub picture from sign-in, null for email
// sign-in). Clients never load that URL themselves: AvatarFile fetches it
// once, crops it to a square, scales it to the pixel size the client draws
// and keeps the PNG on disk, so later launches read the file and make no
// request. The file name is a hash of the URL and size, so a new picture
// (a new URL) is fetched again and an old one is removed.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	_ "image/gif"
	_ "image/jpeg"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	avatarMaxBytes   = 8 << 20
	avatarMinPixels  = 16
	avatarMaxPixels  = 512
	avatarFilePrefix = "avatar-"
)

// avatarLocks keeps two callers from fetching the same picture at once.
var avatarLocks sync.Map

// AvatarURL is the profile's `avatar_url` when it is a usable https URL,
// else "" (null, empty, or anything a client should not load).
func AvatarURL(profile map[string]any) string {
	raw, _ := profile["avatar_url"].(string)
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if raw == "" || err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return ""
	}
	return raw
}

var googleSize = regexp.MustCompile(`=s\d+(-c)?$`)

// avatarSourceURL asks the provider for a picture at least `pixels` wide,
// so a small default (Google's 96 px) is not blown up on a Retina screen.
func avatarSourceURL(raw string, pixels int) string {
	want := pixels
	if want < 128 {
		want = 128
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := strings.ToLower(parsed.Hostname())
	switch {
	case strings.HasSuffix(host, ".googleusercontent.com"):
		if googleSize.MatchString(parsed.Path) {
			parsed.Path = googleSize.ReplaceAllString(parsed.Path, "=s"+strconv.Itoa(want)+"-c")
			parsed.RawPath = ""
			return parsed.String()
		}
	case host == "avatars.githubusercontent.com":
		query := parsed.Query()
		query.Set("s", strconv.Itoa(want))
		parsed.RawQuery = query.Encode()
		return parsed.String()
	}
	return raw
}

// AvatarFileName is where AvatarFile keeps `raw` drawn at `pixels`.
func AvatarFileName(raw string, pixels int) string {
	sum := sha256.Sum256([]byte(raw + "\n" + strconv.Itoa(pixels)))
	return avatarFilePrefix + hex.EncodeToString(sum[:12]) + ".png"
}

// AvatarFile returns a square PNG of the picture at `raw`, `pixels` wide,
// kept in `dir`. It reads the network only when the file is missing.
func AvatarFile(ctx context.Context, client *http.Client, dir, raw string, pixels int) (string, error) {
	if AvatarURL(map[string]any{"avatar_url": raw}) == "" {
		return "", errors.New("avatar URL must be https")
	}
	if pixels < avatarMinPixels || pixels > avatarMaxPixels {
		return "", fmt.Errorf("avatar size must be %d to %d pixels", avatarMinPixels, avatarMaxPixels)
	}
	path := filepath.Join(dir, AvatarFileName(raw, pixels))
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	lock, _ := avatarLocks.LoadOrStore(path, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, avatarSourceURL(raw, pixels), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "image/png,image/jpeg,image/webp,image/gif")
	response, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("avatar HTTP %d", response.StatusCode)
	}
	source, _, err := image.Decode(io.LimitReader(response.Body, avatarMaxBytes))
	if err != nil {
		return "", fmt.Errorf("avatar image: %w", err)
	}
	encoded := SquareAvatar(source, pixels)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	temp, err := os.CreateTemp(dir, ".avatar-*.png")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	if err = png.Encode(temp, encoded); err != nil {
		temp.Close()
		return "", err
	}
	if err = temp.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(temp.Name(), path); err != nil {
		return "", err
	}
	removeOtherAvatars(dir, raw, filepath.Base(path))
	return path, nil
}

// SquareAvatar crops the middle square of `source` and scales it to
// `pixels` with Catmull-Rom, which keeps a downscaled face sharp.
func SquareAvatar(source image.Image, pixels int) *image.NRGBA {
	bounds := source.Bounds()
	side := min(bounds.Dx(), bounds.Dy())
	crop := image.Rect(0, 0, side, side).Add(image.Pt(
		bounds.Min.X+(bounds.Dx()-side)/2,
		bounds.Min.Y+(bounds.Dy()-side)/2,
	))
	out := image.NewNRGBA(image.Rect(0, 0, pixels, pixels))
	draw.CatmullRom.Scale(out, out.Bounds(), source, crop, draw.Src, nil)
	return out
}

// removeOtherAvatars drops pictures of earlier URLs, keeping every size
// of the current one (desktop and iPhone draw different sizes).
func removeOtherAvatars(dir, raw, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	current := map[string]bool{keep: true}
	for pixels := avatarMinPixels; pixels <= avatarMaxPixels; pixels++ {
		current[AvatarFileName(raw, pixels)] = true
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, avatarFilePrefix) && strings.HasSuffix(name, ".png") && !current[name] {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// AvatarCacheDir is where this device keeps the picture:
// ~/Library/Caches/Fennec/avatars on macOS and in the iOS app's sandbox.
func AvatarCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Fennec", "avatars"), nil
}

// Avatar is the `account.avatar` call: the local PNG of the signed-in
// account's picture, or "" when the URL is not usable.
func (m *Manager) Avatar(ctx context.Context, raw string, pixels int) (string, error) {
	if AvatarURL(map[string]any{"avatar_url": raw}) == "" {
		return "", nil
	}
	dir, err := AvatarCacheDir()
	if err != nil {
		return "", err
	}
	return AvatarFile(ctx, nil, dir, raw, pixels)
}
