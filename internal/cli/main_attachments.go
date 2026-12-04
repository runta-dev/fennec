package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"fennec/internal/board"
)

// mainUploadChunk is the size of each piece of a main channel image sent to
// the cloud computer: a screenshot goes in one or two calls, and a slow link
// still finishes each call well inside its deadline.
const mainUploadChunk = 128 << 10

// pushWriteAttachments sends the attachments of a cloud write that needs
// them to be there first: a main channel post, or a new request or
// follow-up (`fen session create|steer --attach`, POST .../continue). Any
// other call sends nothing.
func pushWriteAttachments(ctx context.Context, remote attachmentCaller, local board.Store, method, path string, raw json.RawMessage) error {
	if method != "POST" || !mainPostPath.MatchString(path) && !startPath.MatchString(path) {
		return nil
	}
	return pushMainAttachments(ctx, remote, local, raw)
}

// pushMainAttachments uploads the images of a main channel post (FEN-294)
// from this Mac's board to the cloud board before the post itself goes
// there. The channel is not replicated, so the replica loop, which only
// carries images of requests, never would. Images this Mac doesn't have are
// left to the cloud board, which refuses the post if it lacks them too.
func pushMainAttachments(ctx context.Context, remote attachmentCaller, local board.Store, raw json.RawMessage) error {
	var post struct {
		Attachments []board.Attachment `json:"attachments"`
	}
	if json.Unmarshal(raw, &post) != nil || len(post.Attachments) == 0 {
		return nil
	}
	if len(post.Attachments) > board.MaxAttachments {
		return board.ErrInvalid
	}
	for _, image := range post.Attachments {
		for offset := int64(0); ; {
			chunk, err := local.ReadAttachmentChunkSize(image.ID, offset, mainUploadChunk)
			if err != nil {
				break // not on this Mac (or done)
			}
			// The thumbnail goes with the post, not with every piece.
			chunk.Attachment.Thumbnail = ""
			attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
			_, err = remote.call(attempt, "POST", "/v1/attachments/"+image.ID, chunk)
			cancel()
			if err != nil {
				return fmt.Errorf("upload attachment: %w", err)
			}
			offset += int64(len(chunk.Data))
			if offset >= chunk.Attachment.Size {
				break
			}
		}
	}
	return nil
}

// pullMainAttachment downloads a channel attachment (image or file) from the
// cloud board into this Mac's local store on demand when it is not cached here.
func pullMainAttachment(ctx context.Context, remote attachmentCaller, local board.Store, id string) error {
	for offset := int64(0); ; {
		attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
		raw, err := remote.call(attempt, "GET", fmt.Sprintf("/v1/attachments/%s/%d", id, offset), nil)
		cancel()
		if err != nil {
			return err
		}
		var chunk board.AttachmentChunk
		if json.Unmarshal(raw, &chunk) != nil || chunk.Attachment.ID != id || chunk.Offset != offset || len(chunk.Data) == 0 {
			return board.ErrInvalid
		}
		if err := local.WriteAttachmentChunk(chunk); err != nil {
			return err
		}
		offset += int64(len(chunk.Data))
		if offset >= chunk.Attachment.Size {
			return nil
		}
	}
}
