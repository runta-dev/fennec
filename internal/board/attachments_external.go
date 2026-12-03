package board

import (
	"bytes"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ImportExternalFile stores a file a routine fetched from an outside service
// (FEN-711: a Discord attachment) so the owner agent can see it and post it
// by ID. It keeps the original bytes and the given name: a PNG, JPEG or WebP
// image becomes an image attachment as is (with a thumbnail, no
// re-encoding), anything else a file attachment with mediaType (detected
// from name and bytes when empty). The file is only stored, never run.
func (s Store) ImportExternalFile(path, name, mediaType string) (Attachment, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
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
	name = sanitizeFileName(name)
	if _, format, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && (format == "png" || format == "jpeg" || format == "webp") {
		if a, err := s.saveAttachment(data, nil); err == nil {
			if validFileName(name) && !strings.EqualFold(name, a.Name) {
				a.Name = name
				if err := writeJSON(filepath.Join(s.attachmentDir(), a.ID+".json"), a); err != nil {
					return Attachment{}, err
				}
			}
			return a, nil
		}
		// Too many pixels to be an image attachment: keep it as a file.
	}
	return s.SaveFile(name, mediaType, data)
}
