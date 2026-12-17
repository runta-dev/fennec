package board

import (
	"bytes"
	"errors"
	"image"
	pixelcolor "image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func attachmentFixture(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 384, 384))
	v := uint32(7)
	for y := 0; y < 384; y++ {
		for x := 0; x < 384; x++ {
			v ^= v << 13
			v ^= v >> 17
			v ^= v << 5
			img.SetNRGBA(x, y, pixelcolor.NRGBA{uint8(v), uint8(v >> 8), uint8(v >> 16), 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func TestRequestImagesPersistAndResumeAcrossReplicas(t *testing.T) {
	a, b := testStore(t), testStore(t)
	data := attachmentFixture(t)
	image, err := a.SaveAttachment(data)
	if err != nil {
		t.Fatal(err)
	}
	if image.Width != 384 || image.Height != 384 || image.Size != int64(len(data)) || !a.HasAttachment(image) {
		t.Fatal("invalid saved metadata")
	}
	again, err := a.SaveAttachment(data)
	if err != nil || again.ID != image.ID {
		t.Fatal("image import did not deduplicate")
	}
	p, _ := a.CreateProject(Project{Name: "Images"})
	request, err := a.CreateRequestWithAttachments(p.ID, "me", "Inspect this screenshot", "", []Attachment{image})
	if err != nil {
		t.Fatal(err)
	}
	exchange(t, a, b)
	remote, _ := b.Request(p.ID, request.Number)
	if len(remote.Messages[0].Attachments) != 1 || b.AttachmentsReady(remote) {
		t.Fatal("metadata was treated as a complete image")
	}
	missing := b.MissingAttachments()
	if len(missing) != 1 || missing[0].Offset != 0 {
		t.Fatal("missing image was not requested")
	}
	first, err := a.ReadAttachmentChunk(image.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.WriteAttachmentChunk(first); err != nil {
		t.Fatal(err)
	}
	if err = b.WriteAttachmentChunk(first); err != nil {
		t.Fatal("lost upload reply was not replayable", err)
	}
	b = Store{Home: b.Home}
	missing = b.MissingAttachments()
	if len(missing) != 1 || missing[0].Offset != int64(len(first.Data)) {
		t.Fatal("partial image did not survive restart")
	}
	for offset := missing[0].Offset; offset < image.Size; {
		chunk, err := a.ReadAttachmentChunk(image.ID, offset)
		if err != nil {
			t.Fatal(err)
		}
		if err = b.WriteAttachmentChunk(chunk); err != nil {
			t.Fatal(err)
		}
		offset += int64(len(chunk.Data))
	}
	if !b.AttachmentsReady(remote) || len(b.MissingAttachments()) != 0 {
		t.Fatal("complete image remained pending")
	}
	actual, err := os.ReadFile(b.AttachmentPath(image))
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatal("original pixels were changed during sync")
	}
	if remote.Status != Working || !remote.Starting() || remote.Session != request.Session {
		t.Fatal("replicated request lost its run", remote)
	}
}
func TestRequestImagesRejectInvalidAndCorruptedUploads(t *testing.T) {
	a, b := testStore(t), testStore(t)
	data := attachmentFixture(t)
	image, err := a.SaveAttachment(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.SaveAttachment([]byte("not an image")); err == nil {
		t.Fatal("non-image accepted")
	}
	if _, err = a.SaveAttachment(make([]byte, MaxImageBytes+1)); err == nil {
		t.Fatal("oversized image accepted")
	}
	bad := image
	bad.ID = "../outside"
	if err = b.WriteAttachmentChunk(AttachmentChunk{Attachment: bad, Data: []byte("x")}); err == nil {
		t.Fatal("path traversal accepted")
	}
	for offset := int64(0); offset < image.Size; {
		chunk, _ := a.ReadAttachmentChunk(image.ID, offset)
		offset += int64(len(chunk.Data))
		if offset == image.Size {
			chunk.Data[len(chunk.Data)-1] ^= 1
			if err = b.WriteAttachmentChunk(chunk); err == nil {
				t.Fatal("corruption accepted")
			}
		} else if err = b.WriteAttachmentChunk(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if b.HasAttachment(image) {
		t.Fatal("corrupt original became visible")
	}
	if _, err = os.Stat(filepath.Join(b.attachmentDir(), image.ID+".part")); !os.IsNotExist(err) {
		t.Fatal("corrupt partial cannot restart")
	}
}

func TestImageInputRequiresResultConfirmationAndHidesThumbnailFromAgent(t *testing.T) {
	s := testStore(t)
	a, err := s.SaveAttachment(attachmentFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.CreateProject(Project{Name: "Input"})
	s.RunID = RunIDs("calm-fox")
	r, err := s.CreateRequestForAgent(p.ID, "me", "Check image", "", []Attachment{a}, "codex")
	if err != nil || r.Session != "calm-fox" || r.Agent != "codex" {
		t.Fatal(r, err)
	}
	// Image delivery reports an uncertain paste as input failure.
	if _, err = s.FailInput(p.ID, r.Number, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Reconcile(p.ID, r.Number, "calm-fox", "live"); !errors.Is(err, ErrConflict) {
		t.Fatal("live process confirmed ambiguous input", err)
	}
	r, err = s.Complete(p.ID, r.Number, "calm-fox", "codex", "Image inspected", Resolved)
	if err != nil {
		t.Fatal(err)
	}
	clean := RequestForAgent(r)
	if clean.Messages[0].Attachments[0].Thumbnail != "" || r.Messages[0].Attachments[0].Thumbnail == "" {
		t.Fatal("agent serialization changed stored thumbnail")
	}
}

func TestPartialRequestMetadataCannotStartBeforeImageReferences(t *testing.T) {
	a, b := testStore(t), testStore(t)
	image, err := a.SaveAttachment(attachmentFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := a.CreateProject(Project{Name: "Partial"})
	request, err := a.CreateRequestWithAttachments(p.ID, "me", "Inspect image", "", []Attachment{image})
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	cut := -1
	for i, event := range out.Events {
		if event.Object == "projects/"+p.ID+"/requests/1.json" && event.Fields["messages"] != nil {
			cut = i
			break
		}
	}
	if cut < 0 {
		t.Fatal("message mutation missing")
	}
	if _, err = b.Sync(Exchange{Events: out.Events[:cut]}); err != nil {
		t.Fatal(err)
	}
	partial, _ := b.Request(p.ID, request.Number)
	// A run replicates after the messages it was given: no run can be seen
	// starting with nothing to deliver.
	if partial.Starting() && len(partial.Messages) == 0 {
		t.Fatal("partial request has a starting run without its messages", partial)
	}
	if _, err = b.Sync(Exchange{Events: out.Events[cut:]}); err != nil {
		t.Fatal(err)
	}
	remote, _ := b.Request(p.ID, request.Number)
	if len(remote.Messages) != 1 || b.AttachmentsReady(remote) {
		t.Fatal("metadata alone made an image request ready", remote)
	}
}

// FEN-468: "nothing missing" is kept while the attachments and every request
// list are unchanged; an attachment that goes away, or a new request that
// needs one, is seen on the next exchange.
func TestNoMissingAttachmentsIsKeptUntilSomethingChanges(t *testing.T) {
	a, b := testStore(t), testStore(t)
	image, err := a.SaveAttachment(attachmentFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := a.CreateProject(Project{Name: "Images"})
	if _, err = a.CreateRequestWithAttachments(p.ID, "me", "Look", "", []Attachment{image}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	age := func(s Store) {
		t.Helper()
		for _, dir := range []string{s.attachmentDir(), filepath.Join(s.projectDir(p.ID), "requests")} {
			if err := os.Chtimes(dir, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	age(a)
	if len(a.MissingAttachments()) != 0 || len(a.MissingAttachments()) != 0 {
		t.Fatal("a saved image counts as missing")
	}
	// Kept: the data file removed with the directory's time put back.
	if err = os.Rename(a.AttachmentPath(image), a.AttachmentPath(image)+".away"); err != nil {
		t.Fatal(err)
	}
	age(a)
	if len(a.MissingAttachments()) != 0 {
		t.Fatal("an unchanged state was checked again")
	}
	// A real change moves the directory's time.
	if err = os.Rename(a.AttachmentPath(image)+".away", filepath.Join(t.TempDir(), "x")); err != nil {
		t.Fatal(err)
	}
	if got := a.MissingAttachments(); len(got) != 1 || got[0].Attachment.ID != image.ID {
		t.Fatalf("a removed image wasn't missed: %+v", got)
	}

	// The other replica: nothing missing, then a request needing an image.
	if _, err = b.CreateProject(Project{Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	if len(b.MissingAttachments()) != 0 {
		t.Fatal("empty replica misses something")
	}
	exchange(t, a, b)
	if got := b.MissingAttachments(); len(got) != 1 || got[0].Attachment.ID != image.ID {
		t.Fatalf("a replicated request's image wasn't requested: %+v", got)
	}
}

func TestFileAttachmentsPersistReplicateAndRejectOversized(t *testing.T) {
	a, b := testStore(t), testStore(t)
	dir := t.TempDir()
	txtPath := filepath.Join(dir, "notes.txt")
	txtData := []byte("hello from fennec file attachment\nline 2\n")
	if err := os.WriteFile(txtPath, txtData, 0600); err != nil {
		t.Fatal(err)
	}
	pdfPath := filepath.Join(dir, "report.pdf")
	pdfData := bytes.Repeat([]byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n"), 12000) // > 256 KB to test chunking
	if err := os.WriteFile(pdfPath, pdfData, 0600); err != nil {
		t.Fatal(err)
	}

	txt, err := a.ImportFile(txtPath)
	if err != nil {
		t.Fatal(err)
	}
	if txt.IsImage() || txt.Name != "notes.txt" || txt.MediaType != "text/plain" || txt.Size != int64(len(txtData)) || txt.Width != 0 || txt.Height != 0 || txt.Thumbnail != "" {
		t.Fatalf("unexpected text attachment: %+v", txt)
	}
	if filepath.Ext(a.AttachmentPath(txt)) != ".txt" {
		t.Fatalf("expected .txt path, got %s", a.AttachmentPath(txt))
	}
	if a.RefreshThumbnail(txt) != "" {
		t.Fatal("non-image attachment returned a thumbnail")
	}

	pdf, err := a.ImportFile(pdfPath)
	if err != nil {
		t.Fatal(err)
	}
	if pdf.IsImage() || pdf.Name != "report.pdf" || pdf.MediaType != "application/pdf" || !a.HasAttachment(pdf) {
		t.Fatalf("unexpected pdf attachment: %+v", pdf)
	}

	// Empty and oversized files are rejected with clear errors.
	emptyPath := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ImportFile(emptyPath); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty file error = %v, want ErrEmpty", err)
	}
	// Staged temporary files keep the caller-provided original display name and MIME type.
	stagedPath := filepath.Join(dir, "fennec-file-123.bin")
	if err := os.WriteFile(stagedPath, []byte("staged docx payload"), 0600); err != nil {
		t.Fatal(err)
	}
	staged, err := a.ImportFileNamed(stagedPath, "Fennec-Launch-Brief (2).docx")
	if err != nil {
		t.Fatal(err)
	}
	if staged.Name != "Fennec-Launch-Brief (2).docx" || filepath.Ext(a.AttachmentPath(staged)) != ".docx" {
		t.Fatalf("staged file did not preserve name/ext: %+v (%s)", staged, a.AttachmentPath(staged))
	}
	bigPath := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(bigPath, make([]byte, MaxFileBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ImportFile(bigPath); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized file error = %v, want ErrTooLarge", err)
	}

	// Chunked replication to another store preserves bytes and metadata.
	for offset := int64(0); offset < pdf.Size; {
		chunk, err := a.ReadAttachmentChunk(pdf.ID, offset)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.WriteAttachmentChunk(chunk); err != nil {
			t.Fatal(err)
		}
		offset += int64(len(chunk.Data))
	}
	if !b.HasAttachment(pdf) {
		t.Fatal("replicated pdf not present in destination store")
	}
	got, err := os.ReadFile(b.AttachmentPath(pdf))
	if err != nil || !bytes.Equal(got, pdfData) {
		t.Fatal("replicated pdf bytes differ")
	}

	// Main channel post + MainThumbnails skips non-image attachments cleanly.
	p, err := a.CreateProject(Project{Name: "Files"})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := a.PostMainWith(p.ID, "me", "please read", false, []Attachment{txt, pdf})
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Attachments) != 2 || msg.Attachments[0].Name != "notes.txt" || msg.Attachments[1].Name != "report.pdf" {
		t.Fatalf("unexpected channel attachments: %+v", msg.Attachments)
	}
	thumbs, err := a.MainThumbnails(p.ID, []int{msg.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(thumbs) != 0 {
		t.Fatalf("expected no thumbnails for non-image files, got %+v", thumbs)
	}
}

func TestImportImageNamedPreservesFilename(t *testing.T) {
	a, b := testStore(t), testStore(t)
	data := attachmentFixture(t)
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "fennec-request-123.image")
	if err := os.WriteFile(imgPath, data, 0600); err != nil {
		t.Fatal(err)
	}

	named, err := a.ImportAttachmentNamed(imgPath, "dashboard-before.png")
	if err != nil {
		t.Fatal(err)
	}
	if !named.IsImage() || named.Name != "dashboard-before.png" {
		t.Fatalf("named image = %+v, want dashboard-before.png", named)
	}

	// Replicating an image chunk preserves its display filename on the peer.
	for offset := int64(0); offset < named.Size; {
		chunk, err := a.ReadAttachmentChunk(named.ID, offset)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.WriteAttachmentChunk(chunk); err != nil {
			t.Fatal(err)
		}
		offset += int64(len(chunk.Data))
	}
	replicated, err := b.attachment(named.ID)
	if err != nil || replicated.Name != "dashboard-before.png" {
		t.Fatalf("replicated image = %+v (err=%v), want dashboard-before.png", replicated, err)
	}

	// Empty name keeps the default image.<ext> name instead of blank.
	unnamed, err := a.ImportAttachmentNamed(imgPath, "   ")
	if err != nil {
		t.Fatal(err)
	}
	if unnamed.Name == "" || unnamed.Name == "file" {
		t.Fatalf("unnamed image = %q, want default image.<ext>", unnamed.Name)
	}
}

func TestReservedExtensionAttachmentsKeepOwnBlob(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{name: "data.json", data: []byte(`{"hello":"world","count":2}`)},
		{name: "x.part", data: []byte("partial-suffix file bytes\n")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, b := testStore(t), testStore(t)
			saved, err := a.SaveFile(tc.name, "", tc.data)
			if err != nil {
				t.Fatal(err)
			}
			if !a.HasAttachment(saved) {
				t.Fatalf("HasAttachment(%s) = false", tc.name)
			}
			blobPath := a.AttachmentPath(saved)
			if blobPath == filepath.Join(a.attachmentDir(), saved.ID+".json") || blobPath == filepath.Join(a.attachmentDir(), saved.ID+".part") {
				t.Fatalf("blob path %q collides with reserved suffix", blobPath)
			}
			chunk, err := a.ReadAttachmentChunk(saved.ID, 0)
			if err != nil {
				t.Fatalf("ReadAttachmentChunk(%s): %v", tc.name, err)
			}
			if !bytes.Equal(chunk.Data, tc.data) {
				t.Fatalf("chunk data = %q, want %q", chunk.Data, tc.data)
			}
			if err := b.WriteAttachmentChunk(chunk); err != nil {
				t.Fatalf("WriteAttachmentChunk(%s): %v", tc.name, err)
			}
			if !b.HasAttachment(saved) {
				t.Fatalf("destination HasAttachment(%s) = false", tc.name)
			}
			got, err := b.ReadAttachmentChunk(saved.ID, 0)
			if err != nil || !bytes.Equal(got.Data, tc.data) {
				t.Fatalf("destination ReadAttachmentChunk(%s) = %q (err=%v), want %q", tc.name, got.Data, err, tc.data)
			}
		})
	}
}
