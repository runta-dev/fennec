package owner

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"
)

func TestIntegrationReadReturnsImagesToTheSameOwnerTurn(t *testing.T) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	original := downloadIntegrationImage
	downloadIntegrationImage = func(_ context.Context, url string) (string, []byte, error) {
		if url != "https://cdn.discordapp.com/attachments/1/2/image.png" {
			t.Fatalf("unexpected image URL: %s", url)
		}
		return "image/png", raw.Bytes(), nil
	}
	t.Cleanup(func() { downloadIntegrationImage = original })
	message, ok := integrationImageMessage(context.Background(), `{"messages":[{"id":"message-id","attachments":["https://cdn.discordapp.com/attachments/1/2/image.png"]}]}`)
	if !ok || message.Role != "user" {
		t.Fatalf("message: %+v", message)
	}
	blocks := message.Content.([]map[string]any)
	found := false
	for _, block := range blocks {
		if block["type"] == "image_url" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no inline image: %+v", blocks)
	}
}
