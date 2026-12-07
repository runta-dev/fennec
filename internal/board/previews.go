package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fennec/internal/pasteimage"
	"fennec/internal/preview"
	"io"
	"net/http"
	"path/filepath"
)

type PreviewReference = preview.Reference

func (s Store) previewStore() preview.Store {
	home := s.PreviewHome
	if home == "" {
		home = s.Home
	}
	return preview.Store{Home: home}
}

func (channel MainChannel) withPreviewAttachments() MainChannel {
	channel = channel.Bare()
	for index := range channel.Messages {
		message := &channel.Messages[index]
		refs := append([]PreviewReference(nil), message.Previews...)
		if message.Quote != nil {
			quote := *message.Quote
			quote.Body, _ = preview.ExtractLegacy(quote.Body)
			message.Quote = &quote
		}
		if message.Form != nil {
			refs = append(refs, message.Form.Previews...)
		}
		if message.Proposal != nil && message.Proposal.Decision != nil {
			refs = append(refs, message.Proposal.Decision.Previews...)
		}
		message.Body, message.Attachments = presentPreviews(message.Body, message.Attachments, refs)
	}
	return channel
}

func (s Store) enrichPreviews(refs []PreviewReference) []PreviewReference {
	if len(refs) == 0 {
		return refs
	}
	out := make([]PreviewReference, len(refs))
	store := s.previewStore()
	for i, ref := range refs {
		if ref.Size == 0 || ref.Name == "" || ref.MIME == "" {
			if metadata, err := store.Metadata(ref.Session, ref.Ref); err == nil {
				if ref.Name == "" {
					ref.Name = metadata.Name
				}
				if ref.MIME == "" {
					ref.MIME = metadata.MIME
				}
				if ref.Size == 0 {
					ref.Size = metadata.Size
				}
				if ref.Title == "" && metadata.Title != "" {
					ref.Title = metadata.Title
				}
			}
		}
		out[i] = ref
	}
	return out
}

func (s Store) previewMetadata(attachment *Attachment) {
	if attachment.Preview == nil {
		return
	}
	ref := attachment.Preview
	metadata, err := s.previewStore().Metadata(ref.Session, ref.Ref)
	if err != nil {
		return
	}
	if attachment.Name == "" || attachment.Name == "Preview" {
		if metadata.Title != "" {
			attachment.Name = metadata.Title
		} else {
			attachment.Name = metadata.Name
		}
	}
	attachment.MediaType, attachment.Size = metadata.MIME, metadata.Size
	if ref.Name == "" {
		ref.Name = metadata.Name
	}
	if ref.MIME == "" {
		ref.MIME = metadata.MIME
	}
	if ref.Size == 0 {
		ref.Size = metadata.Size
	}
	if image, ok := s.previewImage(*ref); ok {
		image.Name = attachment.Name
		image.Preview = ref
		*attachment = image
	}
}

func (s Store) previewImage(ref PreviewReference) (Attachment, bool) {
	digest := sha256.Sum256([]byte(ref.Session + "/" + ref.Ref))
	cache := filepath.Join(s.attachmentDir(), "preview-"+hex.EncodeToString(digest[:])+".json")
	var cached Attachment
	if readJSON(cache, &cached) == nil && cached.IsImage() && s.HasAttachment(cached) {
		return cached, true
	}
	file, metadata, err := s.previewStore().Open(ref.Session, ref.Ref)
	if err != nil {
		return Attachment{}, false
	}
	defer file.Close()
	var header [512]byte
	count, _ := file.Read(header[:])
	mediaType := http.DetectContentType(header[:count])
	heif := isHEIFImage(header[:count])
	if mediaType != "image/png" && mediaType != "image/jpeg" && mediaType != "image/webp" && mediaType != "image/gif" && !heif {
		return Attachment{}, false
	}
	if metadata.Size > pasteimage.MaxBytes {
		return Attachment{}, false
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return Attachment{}, false
	}
	data, err := io.ReadAll(io.LimitReader(file, pasteimage.MaxBytes+1))
	if err != nil || len(data) > pasteimage.MaxBytes {
		return Attachment{}, false
	}
	var image Attachment
	if mediaType == "image/gif" || heif || len(data) > MaxImageBytes {
		image, err = s.ImportImage(data)
	} else {
		image, err = s.SaveAttachment(data)
	}
	if err != nil {
		return Attachment{}, false
	}
	if err = writeJSON(cache, image); err != nil {
		return Attachment{}, false
	}
	return image, true
}

func (s Store) mainPreviews(channel MainChannel) MainChannel {
	channel = channel.withPreviewAttachments()
	for index := range channel.Messages {
		for image := range channel.Messages[index].Attachments {
			s.previewMetadata(&channel.Messages[index].Attachments[image])
			channel.Messages[index].Attachments[image].Thumbnail = ""
		}
	}
	return channel
}

func extractLegacyPreviews(text string) (string, []PreviewReference) {
	return preview.ExtractLegacy(text)
}

func previewAttachments(refs []PreviewReference) ([]Attachment, error) {
	if len(refs) > 16 {
		return nil, ErrInvalid
	}
	var attachments []Attachment
	for _, ref := range refs {
		if !ref.Valid() {
			return nil, ErrInvalid
		}
		digest := sha256.Sum256([]byte(ref.Session + "/" + ref.Ref))
		title := ref.Title
		if title == "" {
			title = ref.Name
		}
		if title == "" {
			title = "Preview"
		}
		mediaType := ref.MIME
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		copy := ref
		attachments = append(attachments, Attachment{ID: hex.EncodeToString(digest[:]), Name: title, MediaType: mediaType, Size: ref.Size, Preview: &copy})
	}
	return attachments, nil
}

func PreviewAttachments(refs []PreviewReference) ([]Attachment, error) {
	return previewAttachments(refs)
}

func presentPreviews(body string, attachments []Attachment, refs []PreviewReference) (string, []Attachment) {
	body, legacy := preview.ExtractLegacy(body)
	refs = append(append([]PreviewReference(nil), refs...), legacy...)
	seen := map[string]bool{}
	out := append([]Attachment(nil), attachments...)
	for _, attachment := range out {
		seen[attachment.ID] = true
		if attachment.Preview != nil {
			digest := sha256.Sum256([]byte(attachment.Preview.Session + "/" + attachment.Preview.Ref))
			seen[hex.EncodeToString(digest[:])] = true
		}
	}
	for _, ref := range refs {
		previews, err := previewAttachments([]PreviewReference{ref})
		if err != nil {
			continue
		}
		attachment := previews[0]
		if !seen[attachment.ID] {
			out = append(out, attachment)
			seen[attachment.ID] = true
		}
	}
	return body, out
}

// PreviewsJSON is a message's previews as the JSON array the owner agent's
// post and thread ask tools take for their previews argument (FEN-873), so
// an agent reading a thread or an event can pass a worker's preview on as
// is instead of asking it to register it again. Empty when there are none.
func PreviewsJSON(refs []PreviewReference) string {
	if len(refs) == 0 {
		return ""
	}
	data, err := json.Marshal(refs)
	if err != nil {
		return ""
	}
	return string(data)
}
