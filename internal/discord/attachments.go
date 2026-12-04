package discord

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Attachment downloads (FEN-711). Discord CDN links carry ex/is/hm
// signatures and stop working after about a day, so a monitor fetches every
// attachment when it sees the message and hands the files to the owner
// agent. They are external data: stored and shown, never run.
const (
	// MaxAttachmentBytes matches the board's per-file limit
	// (board.MaxFileBytes): a larger file could not be posted anyway.
	MaxAttachmentBytes   = 8 << 20
	maxAttachmentsPerMsg = 10
	attachmentTimeout    = 90 * time.Second
	attachmentKeep       = 3 * 24 * time.Hour
)

// AttachmentRef is an attachment as Discord describes it.
type AttachmentRef struct {
	ID          string
	Filename    string
	ContentType string
	Size        int64
	URL         string
}

// EventAttachment is one attachment in a Routine event: the downloaded file
// (Path, inside the state folder) or why it was not downloaded (Skipped).
type EventAttachment struct {
	Path      string `json:"path,omitempty"`
	Name      string `json:"name"`
	MediaType string `json:"media_type,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Skipped   string `json:"skipped,omitempty"`
}

// AttachmentDir is where a monitor keeps downloaded attachments: inside
// FENNEC_TRIGGER_STATE when it runs as a Routine, so the thread service may
// pick the files up.
func AttachmentDir(home string) string {
	if dir := strings.TrimSpace(os.Getenv("FENNEC_TRIGGER_STATE")); dir != "" {
		return filepath.Join(dir, "attachments")
	}
	return filepath.Join(home, ".fen", "discord", "attachments")
}

var attachmentHosts = map[string]bool{
	"cdn.discordapp.com":   true,
	"media.discordapp.net": true,
}

// normalizeAttachmentURL accepts only Discord CDN attachment links and
// turns a media proxy preview (media.discordapp.net, resized) into the
// original on cdn.discordapp.com. key identifies the attachment.
func normalizeAttachmentURL(raw string) (u string, key string, ok bool) {
	p, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || p.Scheme != "https" || !attachmentHosts[strings.ToLower(p.Host)] || p.User != nil {
		return "", "", false
	}
	if !strings.HasPrefix(p.Path, "/attachments/") && !strings.HasPrefix(p.Path, "/ephemeral-attachments/") {
		return "", "", false
	}
	segs := strings.Split(strings.Trim(p.Path, "/"), "/")
	if len(segs) != 4 || !isSnowflake(segs[1]) || !isSnowflake(segs[2]) || segs[3] == "" {
		return "", "", false
	}
	q := p.Query()
	for _, k := range []string{"width", "height", "format", "quality", "animated"} {
		q.Del(k)
	}
	p.Host = "cdn.discordapp.com"
	p.RawQuery = q.Encode()
	p.Fragment = ""
	return p.String(), segs[2], true
}

// attachmentFromURL describes an attachment known only by its link (Discord
// Web): its name is the link's last path segment.
func attachmentFromURL(raw string) (AttachmentRef, bool) {
	u, key, ok := normalizeAttachmentURL(raw)
	if !ok {
		return AttachmentRef{}, false
	}
	p, _ := url.Parse(u)
	name := path.Base(p.Path)
	if un, err := url.PathUnescape(name); err == nil {
		name = un
	}
	return AttachmentRef{ID: key, Filename: name, URL: u}, true
}

// webAttachments turns the links Discord Web shows for a message into
// attachments, one per attachment ID, preferring the original over a preview.
func webAttachments(links []string) []AttachmentRef {
	var out []AttachmentRef
	index := map[string]int{}
	original := map[string]bool{}
	for _, l := range links {
		a, ok := attachmentFromURL(l)
		if !ok {
			continue
		}
		direct := strings.HasPrefix(strings.TrimSpace(l), "https://cdn.discordapp.com/")
		if i, dup := index[a.ID]; dup {
			if direct && !original[a.ID] {
				out[i], original[a.ID] = a, true
			}
			continue
		}
		index[a.ID], original[a.ID] = len(out), direct
		out = append(out, a)
	}
	return out
}

// attachmentClient fetches Discord CDN files: no cookies or tokens (the
// links are signed), redirects only to the CDN hosts.
var attachmentClient = &http.Client{
	Timeout: attachmentTimeout,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Scheme != "https" || !attachmentHosts[strings.ToLower(req.URL.Host)] {
			return errors.New("redirect off the Discord CDN")
		}
		return nil
	},
}

// DownloadAttachments fetches a message's attachments into
// dir/<messageID>/ and reports each one: its path, or why it was skipped.
// It never logs the signed links.
func DownloadAttachments(ctx context.Context, dir, messageID string, refs []AttachmentRef) []EventAttachment {
	if len(refs) == 0 {
		return nil
	}
	pruneAttachments(dir, time.Now())
	msgDir := filepath.Join(dir, safeSegment(messageID))
	out := make([]EventAttachment, 0, len(refs))
	for i, ref := range refs {
		name := safeFileName(ref.Filename)
		ea := EventAttachment{Name: name, MediaType: cleanMediaType(ref.ContentType), Size: ref.Size}
		switch {
		case i >= maxAttachmentsPerMsg:
			ea.Skipped = fmt.Sprintf("more than %d attachments on one message", maxAttachmentsPerMsg)
		case ref.Size > MaxAttachmentBytes:
			ea.Skipped = fmt.Sprintf("larger than the %d MB limit", MaxAttachmentBytes>>20)
		default:
			u, _, ok := normalizeAttachmentURL(ref.URL)
			if !ok {
				ea.Skipped = "not a Discord CDN link"
				break
			}
			if err := os.MkdirAll(msgDir, 0700); err != nil {
				ea.Skipped = "could not create the download folder"
				break
			}
			dst := filepath.Join(msgDir, fmt.Sprintf("%02d-%s", i+1, name))
			size, mt, err := fetchAttachment(ctx, u, dst)
			if err != nil {
				ea.Skipped = err.Error()
				log.Printf("discord: attachment %s of message %s not downloaded: %v", name, messageID, err)
				break
			}
			ea.Path, ea.Size = dst, size
			if ea.MediaType == "" || ea.MediaType == "application/octet-stream" {
				ea.MediaType = mt
			}
		}
		out = append(out, ea)
	}
	return out
}

type attachmentError string

func (e attachmentError) Error() string { return string(e) }

func fetchAttachment(ctx context.Context, rawURL, dst string) (int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, attachmentTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, "", attachmentError("bad link")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; attachment-fetch)")
	resp, err := attachmentClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, "", attachmentError("download timed out")
		}
		return 0, "", attachmentError("download failed")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone:
		return 0, "", attachmentError(fmt.Sprintf("the link has expired or was removed (HTTP %d)", resp.StatusCode))
	case resp.StatusCode != http.StatusOK:
		return 0, "", attachmentError(fmt.Sprintf("download failed (HTTP %d)", resp.StatusCode))
	}
	if resp.ContentLength > MaxAttachmentBytes {
		return 0, "", attachmentError(fmt.Sprintf("larger than the %d MB limit", MaxAttachmentBytes>>20))
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".part-*")
	if err != nil {
		return 0, "", attachmentError("could not write the file")
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, MaxAttachmentBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, "", attachmentError("download interrupted")
	}
	if n > MaxAttachmentBytes {
		return 0, "", attachmentError(fmt.Sprintf("larger than the %d MB limit", MaxAttachmentBytes>>20))
	}
	if n == 0 {
		return 0, "", attachmentError("empty file")
	}
	if err := os.Chmod(tmp.Name(), 0600); err != nil {
		return 0, "", attachmentError("could not write the file")
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return 0, "", attachmentError("could not write the file")
	}
	return n, cleanMediaType(resp.Header.Get("Content-Type")), nil
}

// pruneAttachments removes message folders older than attachmentKeep: by
// then the thread service has copied what it needed into the board.
func pruneAttachments(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < attachmentKeep {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
}

func cleanMediaType(mt string) string {
	parsed, _, err := mime.ParseMediaType(strings.TrimSpace(mt))
	if err != nil || len(parsed) > 128 || !strings.Contains(parsed, "/") {
		return ""
	}
	return parsed
}

// safeFileName keeps the original name as far as a file name can: no path
// separators, control characters or leading dots, at most 200 bytes.
func safeFileName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > 200 {
			break
		}
		b.WriteRune(r)
	}
	out := strings.TrimLeft(strings.TrimSpace(b.String()), ".")
	if out == "" {
		return "attachment"
	}
	return out
}

func safeSegment(s string) string {
	if isSnowflake(s) {
		return s
	}
	return "message"
}
