package owner

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
)

func TestIntegrationImagesLive(t *testing.T) {
	path := os.Getenv("FENNEC_LIVE_INTEGRATION_IMAGES")
	if path == "" {
		t.Skip("set FENNEC_LIVE_INTEGRATION_IMAGES to a Discord web-read JSON file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	message, ok := integrationImageMessage(context.Background(), string(data))
	if !ok {
		t.Fatal("no Discord image was decoded")
	}
	blocks := message.Content.([]map[string]any)
	t.Logf("decoded %d content blocks", len(blocks))
}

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
			rawURL := block["image_url"].(map[string]any)["url"].(string)
			_, encoded, _ := strings.Cut(rawURL, ",")
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := png.Decode(bytes.NewReader(decoded)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !found {
		t.Fatalf("no inline image: %+v", blocks)
	}
}
