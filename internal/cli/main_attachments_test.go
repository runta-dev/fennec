package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"testing"

	"fennec/internal/board"
)

// cloudBoard answers attachment uploads with a board of its own.
type cloudBoard struct {
	store board.Store
	calls int
}

func (c *cloudBoard) call(_ context.Context, method, path string, body any) (json.RawMessage, error) {
	c.calls++
	raw, _ := json.Marshal(body)
	var chunk board.AttachmentChunk
	if method != "POST" || json.Unmarshal(raw, &chunk) != nil || path != "/v1/attachments/"+chunk.Attachment.ID {
		return nil, board.ErrInvalid
	}
	return nil, c.store.WriteAttachmentChunk(chunk)
}

func TestMainPostSendsItsImagesToTheCloudFirst(t *testing.T) {
	mac := board.Store{Home: t.TempDir(), Role: "local"}
	cloud := &cloudBoard{store: board.Store{Home: t.TempDir(), Role: "cloud"}}
	// Noise compresses badly, so the file takes several pieces.
	img := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	v := uint32(9)
	for i := range img.Pix {
		v ^= v << 13
		v ^= v >> 17
		v ^= v << 5
		img.Pix[i] = uint8(v)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	img.Set(0, 0, color.White)
	var data bytes.Buffer
	png.Encode(&data, img)
	saved, err := mac.SaveAttachment(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if saved.Size <= mainUploadChunk {
		t.Fatalf("fixture is %d bytes, one piece", saved.Size)
	}
	post, _ := json.Marshal(map[string]any{"author": "p", "body": "", "attachments": []board.Attachment{saved}})
	if err := pushMainAttachments(context.Background(), cloud, mac, post); err != nil {
		t.Fatal(err)
	}
	if !cloud.store.HasAttachment(saved) || cloud.calls < 2 {
		t.Fatalf("cloud has it: %v after %d calls", cloud.store.HasAttachment(saved), cloud.calls)
	}
	if _, err := cloud.store.PostMainWith("p1", "p", "", false, []board.Attachment{{ID: saved.ID}}); err != nil {
		t.Fatalf("post after upload: %v", err)
	}
	// A post without images sends nothing.
	cloud.calls = 0
	if err := pushMainAttachments(context.Background(), cloud, mac, json.RawMessage(`{"body":"hi"}`)); err != nil || cloud.calls != 0 {
		t.Fatalf("text post: %v, %d calls", err, cloud.calls)
	}
}
