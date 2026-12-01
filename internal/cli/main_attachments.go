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
				return fmt.Errorf("upload image: %w", err)
			}
			offset += int64(len(chunk.Data))
			if offset >= chunk.Attachment.Size {
				break
			}
		}
	}
	return nil
}
