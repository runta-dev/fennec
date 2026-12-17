package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"fennec/internal/board"
)

// cloudBoard answers attachment uploads and downloads with a board of its own.
type cloudBoard struct {
	store board.Store
	calls int
}

func (c *cloudBoard) call(_ context.Context, method, path string, body any) (json.RawMessage, error) {
	c.calls++
	if method == "GET" && strings.HasPrefix(path, "/v1/attachments/") {
		parts := strings.Split(strings.TrimPrefix(path, "/v1/attachments/"), "/")
		if len(parts) != 2 {
			return nil, board.ErrInvalid
		}
		offset, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return nil, board.ErrInvalid
		}
		chunk, err := c.store.ReadAttachmentChunk(parts[0], offset)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(chunk)
		return raw, err
	}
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

func TestMainPostSendsFilesAndPullsOnDemand(t *testing.T) {
	mac := board.Store{Home: t.TempDir(), Role: "local"}
	otherMac := board.Store{Home: t.TempDir(), Role: "local"}
	cloud := &cloudBoard{store: board.Store{Home: t.TempDir(), Role: "cloud"}}

	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "spec.pdf")
	pdfBytes := bytes.Repeat([]byte("%PDF-1.4\n(spec content) Tj\n"), 8000)
	if err := os.WriteFile(pdfPath, pdfBytes, 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := mac.ImportFile(pdfPath)
	if err != nil {
		t.Fatal(err)
	}
	post, _ := json.Marshal(map[string]any{"author": "p", "body": "check spec", "attachments": []board.Attachment{saved}})
	if err := pushMainAttachments(context.Background(), cloud, mac, post); err != nil {
		t.Fatal(err)
	}
	if !cloud.store.HasAttachment(saved) {
		t.Fatal("cloud did not receive uploaded file")
	}
	// Another Mac pulls the file on demand when opening it.
	if err := pullMainAttachment(context.Background(), cloud, otherMac, saved.ID); err != nil {
		t.Fatal(err)
	}
	if !otherMac.HasAttachment(saved) {
		t.Fatal("other Mac did not save pulled file")
	}
	got, err := os.ReadFile(otherMac.AttachmentPath(saved))
	if err != nil || !bytes.Equal(got, pdfBytes) {
		t.Fatal("pulled file bytes differ")
	}
}

// `fen session steer --attach` imports the file into this Mac's board, then
// posts the follow-up to the cloud: the bytes must reach the cloud first.
func TestSteerSendsItsFilesToTheCloudFirst(t *testing.T) {
	mac := board.Store{Home: t.TempDir(), Role: "local"}
	path := filepath.Join(t.TempDir(), "pr.diff")
	if err := os.WriteFile(path, []byte("diff --git a/x b/x\n"), 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := mac.ImportFileNamed(path, "pr.diff")
	if err != nil {
		t.Fatal(err)
	}
	steer, _ := json.Marshal(map[string]any{"author": "p", "body": "see diff", "attachments": []board.Attachment{saved}})
	for _, skip := range []struct{ method, path string }{
		{"GET", "/v1/projects/p1/requests/7/continue"},
		{"POST", "/v1/projects/p1/requests/7/links"},
	} {
		cloud := &cloudBoard{store: board.Store{Home: t.TempDir(), Role: "cloud"}}
		if err := pushWriteAttachments(context.Background(), cloud, mac, skip.method, skip.path, steer); err != nil || cloud.calls != 0 {
			t.Fatalf("%s %s: %v, %d calls", skip.method, skip.path, err, cloud.calls)
		}
	}
	cloud := &cloudBoard{store: board.Store{Home: t.TempDir(), Role: "cloud"}}
	if err := pushWriteAttachments(context.Background(), cloud, mac, "POST", "/v1/projects/p1/requests/7/continue", steer); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(cloud.store.AttachmentPath(saved))
	if !cloud.store.HasAttachment(saved) || err != nil || string(got) != "diff --git a/x b/x\n" {
		t.Fatalf("cloud lacks the steer file: %v", err)
	}
}

func TestSteerSendsJSONFileToTheCloudFirst(t *testing.T) {
	mac := board.Store{Home: t.TempDir(), Role: "local"}
	payload := []byte(`{"hello":"world"}`)
	path := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := mac.ImportFileNamed(path, "data.json")
	if err != nil {
		t.Fatal(err)
	}
	steer, _ := json.Marshal(map[string]any{"author": "p", "body": "see json", "attachments": []board.Attachment{saved}})
	cloud := &cloudBoard{store: board.Store{Home: t.TempDir(), Role: "cloud"}}
	if err := pushWriteAttachments(context.Background(), cloud, mac, "POST", "/v1/projects/p1/requests/7/continue", steer); err != nil {
		t.Fatal(err)
	}
	if cloud.calls == 0 {
		t.Fatal("expected upload call to remote fake, got 0 calls")
	}
	got, err := os.ReadFile(cloud.store.AttachmentPath(saved))
	if !cloud.store.HasAttachment(saved) || err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("cloud lacks the steer json file: has=%v err=%v got=%q", cloud.store.HasAttachment(saved), err, got)
	}
}
