package board

import (
	"os"
	"testing"
)

func TestMissingImageDoesNotBlockReadyRequest(t *testing.T) {
	a, b := testStore(t), testStore(t)
	img, err := a.SaveAttachment(attachmentFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a.RunID = RunIDs("ready-image", "ready-text")
	p, _ := a.CreateProject(Project{Name: "Ready work"})
	first, err := a.CreateRequestWithAttachments(p.ID, "me", "Pending image", "", []Attachment{img})
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.CreateRequest(p.ID, "me", "Ready text", "")
	if err != nil {
		t.Fatal(err)
	}
	exchange(t, a, b)
	// Each request has its own run; the one without images can start while
	// the other's image is still on its way (the scheduler starts a run only
	// once its images are here).
	ready, _ := b.Request(p.ID, second.Number)
	pending, _ := b.Request(p.ID, first.Number)
	if !ready.Starting() || ready.Session != "ready-text" || !b.AttachmentsReady(ready) {
		t.Fatal("pending image blocked ready work", ready)
	}
	if !pending.Starting() || pending.Session != "ready-image" || b.AttachmentsReady(pending) {
		t.Fatal("image request ready before its image arrived", pending)
	}
	for offset := int64(0); offset < img.Size; {
		chunk, err := a.ReadAttachmentChunkSize(img.ID, offset, 32<<10)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.WriteAttachmentChunk(chunk); err != nil {
			t.Fatal(err)
		}
		offset += int64(len(chunk.Data))
	}
	if !b.AttachmentsReady(pending) {
		t.Fatal("image arrived but the request is not ready")
	}
}

func TestImportCompressesBeforeHashingAndReplicatesWebP(t *testing.T) {
	a, b := testStore(t), testStore(t)
	path := t.TempDir() + "/source.png"
	if err := os.WriteFile(path, attachmentFixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	img, err := a.ImportAttachment(path)
	if err != nil {
		t.Fatal(err)
	}
	if img.MediaType != "image/webp" || !a.HasAttachment(img) {
		t.Fatal("not WebP", img.MediaType)
	}
	for offset := int64(0); offset < img.Size; {
		chunk, err := a.ReadAttachmentChunkSize(img.ID, offset, 32<<10)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.WriteAttachmentChunk(chunk); err != nil {
			t.Fatal(err)
		}
		offset += int64(len(chunk.Data))
	}
	if !b.HasAttachment(img) {
		t.Fatal("WebP did not survive replication")
	}
}
