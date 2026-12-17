package board

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fennec/internal/pasteimage"
	"fmt"
	"image"
	pixelcolor "image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// Match herdr-core terminal.put, the existing terminal image-paste transport.
const MaxImageBytes = 8 << 20
const MaxFileBytes = MaxImageBytes
const AttachmentChunkBytes = 256 << 10
const MaxAttachments = 8

// ErrTooLarge reports an attachment that exceeds MaxImageBytes / MaxFileBytes.
var ErrTooLarge = errors.New("attachment too large")

// ErrEmpty reports a zero-byte file attachment.
var ErrEmpty = errors.New("attachment is empty")

var attachmentID = regexp.MustCompile(`^[a-f0-9]{64}$`)
var attachmentMediaType = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]*/[a-z0-9][a-z0-9!#$&^_.+-]*$`)
var safeFileExt = regexp.MustCompile(`^\.[a-z0-9]{1,12}$`)

type Attachment struct {
	Preview   *PreviewReference `json:"preview,omitempty"`
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	MediaType string            `json:"media_type"`
	Size      int64             `json:"size"`
	Width     int               `json:"width"`
	Height    int               `json:"height"`
	Thumbnail string            `json:"thumbnail"`
}
type MissingAttachment struct {
	Attachment Attachment `json:"attachment"`
	Offset     int64      `json:"offset"`
}
type AttachmentChunk struct {
	Attachment Attachment `json:"attachment"`
	Offset     int64      `json:"offset"`
	Data       []byte     `json:"data"`
}

// IsImage reports whether a is a raster image attachment (PNG, JPEG or WebP).
func (a Attachment) IsImage() bool {
	return a.MediaType == "image/png" || a.MediaType == "image/jpeg" || a.MediaType == "image/webp"
}

func validFileName(name string) bool {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) || name == "." || name == ".." {
		return false
	}
	if filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		return false
	}
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7f {
			return false
		}
	}
	return true
}

func validMediaType(mt string) bool {
	return len(mt) > 0 && len(mt) <= 128 && attachmentMediaType.MatchString(mt)
}

func sanitizeOptionalFileName(name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, `\`, "/")))
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > 255 {
			break
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return ""
	}
	return out
}

func sanitizeFileName(name string) string {
	if out := sanitizeOptionalFileName(name); out != "" {
		return out
	}
	return "file"
}

func fileExtension(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	// Avoid colliding with <id>.json metadata and <id>.part upload temp files.
	if ext == ".json" || ext == ".part" {
		return ".bin"
	}
	if safeFileExt.MatchString(ext) {
		return ext
	}
	return ".bin"
}

var extraMediaTypes = map[string]string{
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".txt":      "text/plain",
	".log":      "text/plain",
	".csv":      "text/csv",
	".tsv":      "text/tab-separated-values",
	".json":     "application/json",
	".jsonl":    "application/x-ndjson",
	".yaml":     "application/yaml",
	".yml":      "application/yaml",
	".toml":     "application/toml",
	".xml":      "application/xml",
	".pdf":      "application/pdf",
	".zip":      "application/zip",
	".gz":       "application/gzip",
	".tar":      "application/x-tar",
	".go":       "text/x-go",
	".rs":       "text/x-rust",
	".py":       "text/x-python",
	".js":       "text/javascript",
	".mjs":      "text/javascript",
	".ts":       "text/typescript",
	".tsx":      "text/typescript",
	".jsx":      "text/javascript",
	".swift":    "text/x-swift",
	".sh":       "text/x-shellscript",
	".sql":      "application/sql",
	".html":     "text/html",
	".css":      "text/css",
	".heic":     "image/heic",
	".heif":     "image/heif",
}

func detectMediaType(name string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	if mt, ok := extraMediaTypes[ext]; ok {
		return mt
	}
	if ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			if parsed, _, err := mime.ParseMediaType(mt); err == nil && validMediaType(parsed) {
				return parsed
			}
		}
	}
	detected := http.DetectContentType(data)
	if parsed, _, err := mime.ParseMediaType(detected); err == nil && validMediaType(parsed) {
		return parsed
	}
	return "application/octet-stream"
}

func validAttachment(a Attachment) bool {
	if !attachmentID.MatchString(a.ID) || a.Size <= 0 {
		return false
	}
	if a.IsImage() {
		return a.Size <= MaxImageBytes && a.Width > 0 && a.Height > 0 && a.Width <= 16384 && a.Height <= 16384 && int64(a.Width)*int64(a.Height) <= 32_000_000 && len(a.Thumbnail) <= 32<<10
	}
	return a.Size <= MaxFileBytes && validFileName(a.Name) && validMediaType(a.MediaType) && a.Width == 0 && a.Height == 0 && a.Thumbnail == ""
}
func (s Store) attachmentDir() string { return filepath.Join(s.root(), "attachments") }
func (s Store) AttachmentPath(a Attachment) string {
	if a.IsImage() {
		ext := ".png"
		if a.MediaType == "image/webp" {
			ext = ".webp"
		}
		if a.MediaType == "image/jpeg" {
			ext = ".jpg"
		}
		return filepath.Join(s.attachmentDir(), a.ID+ext)
	}
	return filepath.Join(s.attachmentDir(), a.ID+fileExtension(a.Name))
}
func (s Store) HasAttachment(a Attachment) bool {
	if !validAttachment(a) {
		return false
	}
	info, err := os.Lstat(s.AttachmentPath(a))
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.Size {
		return false
	}
	var saved Attachment
	if readJSON(filepath.Join(s.attachmentDir(), a.ID+".json"), &saved) != nil {
		return false
	}
	if saved.ID != a.ID || saved.Size != a.Size || saved.MediaType != a.MediaType {
		return false
	}
	if a.IsImage() {
		return saved.Width == a.Width && saved.Height == a.Height
	}
	return saved.Name == a.Name
}
func (s Store) ImportAttachment(path string) (Attachment, error) {
	return s.ImportAttachmentNamed(path, "")
}

// ImportAttachmentNamed is ImportAttachment with an optional original display
// filename (FEN-973). When name is empty, the default "image.<ext>" is kept.
func (s Store) ImportAttachmentNamed(path, name string) (Attachment, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Attachment{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return Attachment{}, ErrInvalid
	}
	if info.Size() > pasteimage.MaxBytes {
		return Attachment{}, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, pasteimage.MaxBytes+1))
	if err != nil {
		return Attachment{}, err
	}
	if len(data) > pasteimage.MaxBytes {
		return Attachment{}, ErrTooLarge
	}
	return s.ImportImageNamed(data, name)
}

// ImportFile stores a non-image regular file (PDF, text, log, zip, code, etc.)
// content-addressed in the board's attachments directory.
func (s Store) ImportFile(path string) (Attachment, error) {
	return s.ImportFileNamed(path, "")
}

// ImportFileNamed is ImportFile with an explicit display name, used when the
// desktop app stages a file into a temporary path so the daemon can read it
// regardless of macOS folder TCC permissions.
func (s Store) ImportFileNamed(path, name string) (Attachment, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Attachment{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return Attachment{}, ErrInvalid
	}
	if info.Size() == 0 {
		return Attachment{}, ErrEmpty
	}
	if info.Size() > MaxFileBytes {
		return Attachment{}, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return Attachment{}, err
	}
	if len(data) == 0 {
		return Attachment{}, ErrEmpty
	}
	if len(data) > MaxFileBytes {
		return Attachment{}, ErrTooLarge
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(path)
	}
	return s.SaveFile(sanitizeFileName(name), "", data)
}

// SaveFile stores raw file bytes content-addressed under the board's
// attachments directory without image decoding or thumbnails.
func (s Store) SaveFile(name, mediaType string, data []byte) (Attachment, error) {
	if len(data) == 0 {
		return Attachment{}, ErrInvalid
	}
	if len(data) > MaxFileBytes {
		return Attachment{}, ErrTooLarge
	}
	name = sanitizeFileName(name)
	if mediaType != "" {
		if parsed, _, err := mime.ParseMediaType(mediaType); err == nil && validMediaType(parsed) {
			mediaType = parsed
		} else {
			mediaType = ""
		}
	}
	if mediaType == "" {
		mediaType = detectMediaType(name, data)
	}
	// Non-image storage must not masquerade as a raster image without dimensions.
	if mediaType == "image/png" || mediaType == "image/jpeg" || mediaType == "image/webp" {
		mediaType = "application/octet-stream"
	}
	sum := sha256.Sum256(data)
	a := Attachment{
		ID:        hex.EncodeToString(sum[:]),
		Name:      name,
		MediaType: mediaType,
		Size:      int64(len(data)),
	}
	if !validAttachment(a) {
		return Attachment{}, ErrInvalid
	}
	if err := os.MkdirAll(s.attachmentDir(), 0700); err != nil {
		return Attachment{}, err
	}
	file, err := os.CreateTemp(s.attachmentDir(), ".file-*")
	if err != nil {
		return Attachment{}, err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return Attachment{}, err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return Attachment{}, err
	}
	if err = file.Close(); err != nil {
		return Attachment{}, err
	}
	if err = os.Rename(file.Name(), s.AttachmentPath(a)); err != nil {
		return Attachment{}, err
	}
	if err = writeJSON(filepath.Join(s.attachmentDir(), a.ID+".json"), a); err != nil {
		return Attachment{}, err
	}
	return a, nil
}

// ImportImage stores image bytes (PNG, JPEG, GIF or WebP) the way an import
// does: compressed to WebP, content-addressed, with a thumbnail. Importing
// the same image again returns the same attachment.
func (s Store) ImportImage(data []byte) (Attachment, error) {
	return s.ImportImageNamed(data, "")
}

// ImportImageNamed is ImportImage with an optional display filename (FEN-973).
func (s Store) ImportImageNamed(data []byte, name string) (Attachment, error) {
	if len(data) > pasteimage.MaxBytes {
		return Attachment{}, ErrTooLarge
	}
	if isHEIFImage(data) {
		converted, err := ConvertImageToPNG("", data)
		if err != nil {
			return Attachment{}, err
		}
		data = converted
	}
	data, decoded, err := pasteimage.CompressImage(data)
	if err != nil {
		return Attachment{}, err
	}
	return s.saveAttachmentNamed(data, decoded, name)
}

// NewAttachment describes an image for the board without storing it: its
// content ID, size, dimensions and thumbnail. Clients that upload in chunks
// (the iPhone app) send this with every chunk.
func NewAttachment(data []byte) (Attachment, error) {
	return newAttachment(data, nil)
}

// newAttachment is NewAttachment for data whose pixels the caller already
// has (decoded, or nil to decode data): an import that just encoded the WebP
// makes the thumbnail from the pixels it encoded, instead of decoding the
// WebP again (FEN-191: 0.1-0.3 s for a screenshot).
func newAttachment(data []byte, decoded image.Image) (Attachment, error) {
	if len(data) == 0 || len(data) > MaxImageBytes {
		return Attachment{}, ErrInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 16384 || cfg.Height > 16384 || int64(cfg.Width)*int64(cfg.Height) > 32_000_000 {
		return Attachment{}, ErrInvalid
	}
	sum := sha256.Sum256(data)
	a := Attachment{ID: hex.EncodeToString(sum[:]), Name: "image." + format, MediaType: "image/" + format, Size: int64(len(data)), Width: cfg.Width, Height: cfg.Height}
	if format == "jpeg" {
		a.Name = "image.jpg"
	}
	if decoded == nil {
		if decoded, _, err = image.Decode(bytes.NewReader(data)); err != nil {
			return Attachment{}, ErrInvalid
		}
	} else if decoded.Bounds().Dx() != cfg.Width || decoded.Bounds().Dy() != cfg.Height {
		return Attachment{}, ErrInvalid
	}
	if a.Thumbnail, err = thumbnail(decoded); err != nil {
		return Attachment{}, err
	}
	if !validAttachment(a) {
		return Attachment{}, ErrInvalid
	}
	return a, nil
}

func (s Store) SaveAttachment(data []byte) (Attachment, error) {
	return s.saveAttachment(data, nil)
}

func (s Store) saveAttachment(data []byte, decoded image.Image) (Attachment, error) {
	return s.saveAttachmentNamed(data, decoded, "")
}

func (s Store) saveAttachmentNamed(data []byte, decoded image.Image, name string) (Attachment, error) {
	a, err := newAttachment(data, decoded)
	if err != nil {
		return Attachment{}, err
	}
	if clean := sanitizeOptionalFileName(name); clean != "" {
		a.Name = clean
	}
	id := a.ID
	if err = os.MkdirAll(s.attachmentDir(), 0700); err != nil {
		return Attachment{}, err
	}
	file, err := os.CreateTemp(s.attachmentDir(), ".image-*")
	if err != nil {
		return Attachment{}, err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return Attachment{}, err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return Attachment{}, err
	}
	if err = file.Close(); err != nil {
		return Attachment{}, err
	}
	if err = os.Rename(file.Name(), s.AttachmentPath(a)); err != nil {
		return Attachment{}, err
	}
	if err = writeJSON(filepath.Join(s.attachmentDir(), id+".json"), a); err != nil {
		return Attachment{}, err
	}
	return a, nil
}

// ThumbnailSide is the pixel side of the square thumbnail: the desktop shows
// request images as 96 pt squares (object-fit cover) on 2x displays.
const ThumbnailSide = 192

const thumbnailPrefix = "data:image/jpeg;base64,"

// thumbnail is a center-cropped square JPEG data URL, area-averaged so text in
// screenshots stays legible, and small enough for validAttachment.
func thumbnail(src image.Image) (string, error) {
	b := src.Bounds()
	crop := min(b.Dx(), b.Dy())
	x0, y0 := b.Min.X+(b.Dx()-crop)/2, b.Min.Y+(b.Dy()-crop)/2
	side := min(crop, ThumbnailSide)
	// Area-average: each output pixel is the exact coverage-weighted mean of
	// the source pixels under it, first across each row, then down columns.
	weights := areaWeights(crop, side)
	line := make([]float64, crop*3)
	rows := make([]float64, side*crop*3)
	// Reading NRGBA and RGBA pixels straight from Pix skips an interface
	// call and a conversion per pixel; the values are the same.
	at := func(x, y int) pixelcolor.NRGBA {
		return pixelcolor.NRGBAModel.Convert(src.At(x, y)).(pixelcolor.NRGBA)
	}
	switch img := src.(type) {
	case *image.NRGBA:
		at = func(x, y int) pixelcolor.NRGBA {
			p := img.Pix[img.PixOffset(x, y):]
			return pixelcolor.NRGBA{p[0], p[1], p[2], p[3]}
		}
	case *image.RGBA:
		if img.Opaque() {
			at = func(x, y int) pixelcolor.NRGBA {
				p := img.Pix[img.PixOffset(x, y):]
				return pixelcolor.NRGBA{p[0], p[1], p[2], 255}
			}
		}
	}
	for y := 0; y < crop; y++ {
		for x := 0; x < crop; x++ {
			// Composite on white, as before: JPEG has no alpha.
			v := at(x0+x, y0+y)
			a := float64(v.A) / 255
			line[x*3] = float64(v.R)*a + 255*(1-a)
			line[x*3+1] = float64(v.G)*a + 255*(1-a)
			line[x*3+2] = float64(v.B)*a + 255*(1-a)
		}
		for x, ws := range weights {
			for _, w := range ws {
				for c := 0; c < 3; c++ {
					rows[(y*side+x)*3+c] += line[w.index*3+c] * w.weight
				}
			}
		}
	}
	thumb := image.NewRGBA(image.Rect(0, 0, side, side))
	for y, ws := range weights {
		for x := 0; x < side; x++ {
			var rgb [3]float64
			for _, w := range ws {
				for c := 0; c < 3; c++ {
					rgb[c] += rows[(w.index*side+x)*3+c] * w.weight
				}
			}
			thumb.SetRGBA(x, y, pixelcolor.RGBA{uint8(min(255, rgb[0]+0.5)), uint8(min(255, rgb[1]+0.5)), uint8(min(255, rgb[2]+0.5)), 255})
		}
	}
	var url string
	for _, quality := range []int{90, 80, 70, 55, 40} {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, thumb, &jpeg.Options{Quality: quality}); err != nil {
			return "", err
		}
		url = thumbnailPrefix + base64.StdEncoding.EncodeToString(out.Bytes())
		if len(url) <= 32<<10 {
			return url, nil
		}
	}
	return "", ErrInvalid
}

type areaWeight struct {
	index  int
	weight float64
}

// areaWeights maps each of out pixels to the in pixels it covers, weighted by
// how much of each it covers; the weights of one output pixel sum to 1.
func areaWeights(in, out int) [][]areaWeight {
	scale := float64(in) / float64(out)
	weights := make([][]areaWeight, out)
	for o := range weights {
		start, end := float64(o)*scale, float64(o+1)*scale
		for i := int(start); i < in && float64(i) < end; i++ {
			cover := min(end, float64(i+1)) - max(start, float64(i))
			if cover > 0 {
				weights[o] = append(weights[o], areaWeight{i, cover / scale})
			}
		}
	}
	return weights
}

// currentThumbnail reports whether a stored thumbnail is the square kind
// thumbnail makes now. Older ones were 128 px on the long side, sampled
// nearest-neighbor, and looked blurry and broken when shown as a 96 pt square.
func currentThumbnail(a Attachment) bool {
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(a.Thumbnail, thumbnailPrefix))
	if err != nil || !strings.HasPrefix(a.Thumbnail, thumbnailPrefix) {
		return false
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	return err == nil && cfg.Width == cfg.Height && cfg.Width == min(a.Width, a.Height, ThumbnailSide)
}

// RefreshThumbnail returns a's thumbnail, remade from the original when it was
// stored by an older version. The remade one is saved with the attachment's
// metadata; request files keep their copy so replication is unaffected.
func (s Store) thumbnailPath(id string) string {
	return filepath.Join(s.attachmentDir(), id+".thumbnail.json")
}

func (s Store) RefreshThumbnail(a Attachment) string {
	if !attachmentID.MatchString(a.ID) || !a.IsImage() {
		return ""
	}
	if a.Thumbnail == "" {
		_ = readJSON(s.thumbnailPath(a.ID), &a.Thumbnail)
	}
	if currentThumbnail(a) {
		return a.Thumbnail
	}
	saved, err := s.attachment(a.ID)
	if err != nil {
		return a.Thumbnail
	}
	if currentThumbnail(saved) {
		return saved.Thumbnail
	}
	if a.Thumbnail == "" {
		a.Thumbnail = saved.Thumbnail
	}
	data, err := os.ReadFile(s.AttachmentPath(saved))
	if err != nil {
		return a.Thumbnail
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return a.Thumbnail
	}
	if saved.Thumbnail, err = thumbnail(decoded); err != nil {
		return a.Thumbnail
	}
	_ = writeJSON(filepath.Join(s.attachmentDir(), saved.ID+".json"), saved)
	return saved.Thumbnail
}

// RequestForUI is r with every attachment's thumbnail brought up to date.
func (s Store) RequestForUI(r Request) Request {
	r.RunningSince = r.runningSince()
	r.Messages = append([]Message(nil), r.Messages...)
	for i := range r.Messages {
		r.Messages[i].Body, r.Messages[i].Attachments = presentPreviews(r.Messages[i].Body, r.Messages[i].Attachments, r.Messages[i].Previews)
		r.Messages[i].Attachments = append([]Attachment(nil), r.Messages[i].Attachments...)
		for j := range r.Messages[i].Attachments {
			a := &r.Messages[i].Attachments[j]
			s.previewMetadata(a)
			a.Thumbnail = s.RefreshThumbnail(*a)
		}
	}
	if r.Origin != nil {
		o := *r.Origin
		o.Body, o.Attachments = presentPreviews(o.Body, o.Attachments, nil)
		o.Attachments = append([]Attachment(nil), o.Attachments...)
		for j := range o.Attachments {
			s.previewMetadata(&o.Attachments[j])
			o.Attachments[j].Thumbnail = s.RefreshThumbnail(o.Attachments[j])
		}
		r.Origin = &o
	}
	return r
}

func (s Store) attachment(id string) (Attachment, error) {
	var a Attachment
	if !attachmentID.MatchString(id) {
		return a, ErrInvalid
	}
	err := readJSON(filepath.Join(s.attachmentDir(), id+".json"), &a)
	if err == nil && (!validAttachment(a) || a.ID != id || !s.HasAttachment(a)) {
		err = ErrInvalid
	}
	return a, err
}

func (s Store) AttachmentURL(id string) (string, error) {
	a, err := s.attachment(id)
	if err != nil {
		return "", err
	}
	return (&url.URL{Scheme: "file", Path: s.AttachmentPath(a)}).String(), nil
}
func (s Store) validateAttachments(images []Attachment) ([]Attachment, error) {
	if len(images) > MaxAttachments {
		return nil, ErrInvalid
	}
	out := []Attachment{}
	seen := map[string]bool{}
	for _, image := range images {
		if seen[image.ID] {
			continue
		}
		a, err := s.attachment(image.ID)
		if err != nil {
			return nil, err
		}
		if a.IsImage() && validFileName(image.Name) {
			a.Name = image.Name
		}
		seen[image.ID] = true
		out = append(out, a)
	}
	return out, nil
}
func RequestAttachments(r Request) []Attachment {
	out := []Attachment{}
	seen := map[string]bool{}
	add := func(list []Attachment) {
		for _, a := range list {
			if !seen[a.ID] {
				out = append(out, a)
				seen[a.ID] = true
			}
		}
	}
	for _, m := range r.Messages {
		add(m.Attachments)
	}
	// FEN-330: the person's images in the thread's origin replicate too.
	if r.Origin != nil {
		add(r.Origin.Attachments)
	}
	return out
}

// Agent reads keep attachment metadata, but never dump UI thumbnail base64
// into the model's text context. Originals reach the TUI through herdr-core.
func RequestForAgent(r Request) Request {
	r.Messages = append([]Message(nil), r.Messages...)
	for i := range r.Messages {
		r.Messages[i].Attachments = append([]Attachment(nil), r.Messages[i].Attachments...)
		for j := range r.Messages[i].Attachments {
			r.Messages[i].Attachments[j].Thumbnail = ""
		}
	}
	if r.Origin != nil {
		o := *r.Origin
		o.Attachments = append([]Attachment(nil), o.Attachments...)
		for j := range o.Attachments {
			o.Attachments[j].Thumbnail = ""
		}
		r.Origin = &o
	}
	return r
}
func (s Store) AttachmentsReady(r Request) bool {
	for _, a := range RequestAttachments(r) {
		if !s.HasAttachment(a) {
			return false
		}
	}
	return true
}
func (s Store) MissingAttachments() []MissingAttachment {
	out := []MissingAttachment{}
	seen := map[string]bool{}
	projects, _ := s.Projects()
	// FEN-468: every sync exchange asked, and the answer is almost always
	// "none". Nothing can go missing while the attachments directory and
	// every request list are unchanged (files are renamed in or removed), so
	// an empty answer is kept for that state. A non-empty one isn't: a
	// download's .part grows in place.
	settled, state := s.attachmentState(projects)
	if v, ok := noMissingAttachments.Load(s.attachmentDir()); ok && settled && v.(string) == state {
		return out
	}
	defer func() {
		if settled && len(out) == 0 {
			noMissingAttachments.Store(s.attachmentDir(), state)
		}
	}()
	for _, p := range projects {
		// Cached per request file; present attachments are remembered
		// (FEN-275: this ran on every sync exchange over every request).
		// requestEntries is ordered newest-first, so recent threads' images
		// are pulled before older history during background catch-up (FEN-587).
		list, _ := s.requestEntries(p.ID)
		for _, c := range list {
			for _, a := range s.entryAttachments(p.ID, c) {
				if !validAttachment(a) || seen[a.ID] || s.hasAttachmentCached(a) {
					continue
				}
				seen[a.ID] = true
				offset := int64(0)
				if info, err := os.Lstat(filepath.Join(s.attachmentDir(), a.ID+".part")); err == nil && info.Mode().IsRegular() && info.Size() < a.Size {
					offset = info.Size()
				}
				out = append(out, MissingAttachment{a, offset})
				if len(out) >= 32 {
					return out
				}
			}
		}
	}
	return out
}

// entryAttachments returns a request's attachments, loading them from the
// request file on demand when the summary came from the digest (which omits
// attachment lists so CLI commands don't decode them) and HasAttachments is
// true.
func (s Store) entryAttachments(project string, c cachedSummary) []Attachment {
	if c.attachmentsLoaded {
		return c.attachments
	}
	path := s.requestPath(project, c.head.Number)
	r, err := s.sharedRequestAt(path, c.key)
	if err != nil {
		return nil
	}
	atts := RequestAttachments(r)
	c.attachments = atts
	c.attachmentsLoaded = true
	summaries.Store(path, c)
	return atts
}

var noMissingAttachments sync.Map // attachments dir -> attachmentState with none missing

// attachmentState names the attachments directory's and every listed
// project's requests directory's versions; settled is false while any of
// them changed within the last second (coarse file times).
func (s Store) attachmentState(projects []Project) (settled bool, state string) {
	var b strings.Builder
	settled = true
	add := func(dir string) {
		key, err := statKey(dir)
		if err != nil {
			fmt.Fprintf(&b, "%s:-;", dir)
			return
		}
		if time.Since(time.Unix(0, key.mtime)) <= time.Second {
			settled = false
		}
		fmt.Fprintf(&b, "%s:%d:%d:%d;", dir, key.size, key.mtime, key.inode)
	}
	add(s.attachmentDir())
	for _, p := range projects {
		add(filepath.Join(s.projectDir(p.ID), "requests"))
	}
	return settled, b.String()
}

func (s Store) ReadAttachmentChunk(id string, offset int64) (AttachmentChunk, error) {
	return s.ReadAttachmentChunkSize(id, offset, AttachmentChunkBytes)
}

// ReadAttachmentChunkSize permits smaller resumable uploads on slow links
// without changing the maximum accepted by older peers.
func (s Store) ReadAttachmentChunkSize(id string, offset int64, size int) (AttachmentChunk, error) {
	if size < 1 || size > AttachmentChunkBytes {
		return AttachmentChunk{}, ErrInvalid
	}
	a, err := s.attachment(id)
	if err != nil {
		return AttachmentChunk{}, err
	}
	if offset < 0 || offset >= a.Size {
		return AttachmentChunk{}, ErrInvalid
	}
	f, err := os.Open(s.AttachmentPath(a))
	if err != nil {
		return AttachmentChunk{}, err
	}
	defer f.Close()
	data := make([]byte, min(int64(size), a.Size-offset))
	_, err = f.ReadAt(data, offset)
	return AttachmentChunk{a, offset, data}, err
}
func (s Store) WriteAttachmentChunk(chunk AttachmentChunk) error {
	a := chunk.Attachment
	if !validAttachment(a) || len(chunk.Data) == 0 || len(chunk.Data) > AttachmentChunkBytes || chunk.Offset < 0 || chunk.Offset >= a.Size || chunk.Offset+int64(len(chunk.Data)) > a.Size {
		return ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if s.HasAttachment(a) {
		return nil
	}
	if err = os.MkdirAll(s.attachmentDir(), 0700); err != nil {
		return err
	}
	path := filepath.Join(s.attachmentDir(), a.ID+".part")
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return ErrInvalid
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if chunk.Offset < info.Size() {
		old := make([]byte, len(chunk.Data))
		if _, err = file.ReadAt(old, chunk.Offset); err != nil || !bytes.Equal(old, chunk.Data) {
			return ErrConflict
		}
		if info.Size() != a.Size {
			return nil
		}
	} else {
		if chunk.Offset != info.Size() {
			return ErrConflict
		}
		if _, err = file.WriteAt(chunk.Data, chunk.Offset); err != nil {
			return err
		}
		if err = file.Sync(); err != nil {
			return err
		}
		if chunk.Offset+int64(len(chunk.Data)) != a.Size {
			return nil
		}
	}
	file.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != a.ID {
		os.Remove(path)
		return ErrInvalid
	}
	if a.IsImage() {
		saved, err := s.saveAttachmentNamed(data, nil, a.Name)
		if err != nil {
			return err
		}
		if saved.Width != a.Width || saved.Height != a.Height || saved.MediaType != a.MediaType {
			return ErrInvalid
		}
	} else {
		saved, err := s.SaveFile(a.Name, a.MediaType, data)
		if err != nil {
			return err
		}
		if saved.Size != a.Size || saved.MediaType != a.MediaType || saved.Name != a.Name {
			return ErrInvalid
		}
	}
	return os.Remove(path)
}
