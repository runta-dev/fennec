package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fennec/internal/preview"
)

type PreviewReference = preview.Reference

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

func (s Store) previewMetadata(attachment *Attachment) {
	if attachment.Preview == nil {
		return
	}
	ref := attachment.Preview
	metadata, err := (preview.Store{Home: s.Home}).Metadata(ref.Session, ref.Ref)
	if err != nil {
		return
	}
	attachment.Name, attachment.MediaType, attachment.Size = metadata.Name, metadata.MIME, metadata.Size
}

func (s Store) mainPreviews(channel MainChannel) MainChannel {
	channel = channel.withPreviewAttachments()
	for index := range channel.Messages {
		for image := range channel.Messages[index].Attachments {
			s.previewMetadata(&channel.Messages[index].Attachments[image])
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
			title = "Preview"
		}
		copy := ref
		attachments = append(attachments, Attachment{ID: hex.EncodeToString(digest[:]), Name: title, MediaType: "application/octet-stream", Preview: &copy})
	}
	return attachments, nil
}

func presentPreviews(body string, attachments []Attachment, refs []PreviewReference) (string, []Attachment) {
	body, legacy := preview.ExtractLegacy(body)
	refs = append(append([]PreviewReference(nil), refs...), legacy...)
	seen := map[string]bool{}
	out := append([]Attachment(nil), attachments...)
	for _, attachment := range out {
		seen[attachment.ID] = true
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
