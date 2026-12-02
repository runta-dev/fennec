package owner

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/board"
)

func makeMinimalPDF(text string, compress bool) []byte {
	stream := []byte("BT /F1 12 Tf 72 720 Td (" + text + ") Tj ET\n")
	var payload []byte
	filter := ""
	if compress {
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		zw.Write(stream)
		zw.Close()
		payload = buf.Bytes()
		filter = "/Filter /FlateDecode "
	} else {
		payload = stream
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	out.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	out.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	out.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n")
	out.WriteString("4 0 obj\n<< " + filter + "/Length 0 >>\nstream\n")
	out.Write(payload)
	out.WriteString("\nendstream\nendobj\n%%EOF\n")
	return out.Bytes()
}

func makeTestZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOwnerReadsTextPDFAndZipAttachments(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	dir := t.TempDir()

	txtPath := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(txtPath, []byte("secret-text-token-42\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pdfPath := filepath.Join(dir, "brief.pdf")
	if err := os.WriteFile(pdfPath, makeMinimalPDF("secret-pdf-token-99", true), 0600); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(dir, "bundle.zip")
	if err := os.WriteFile(zipPath, makeTestZip(t, map[string]string{"src/main.go": "package main\n"}), 0600); err != nil {
		t.Fatal(err)
	}

	txt, err := store.ImportFile(txtPath)
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := store.ImportFile(pdfPath)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := store.ImportFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}

	runner := Runner{Store: store}
	parts := runner.contentWith("Please inspect these files", []board.MainMessage{
		{ID: 1, Author: "me", Body: "Please inspect these files", Attachments: []board.Attachment{txt, pdf, archive}},
	}, nil)

	var joined strings.Builder
	for _, part := range parts {
		if part["type"] == "image_url" {
			t.Fatalf("non-image attachment sent as image_url: %+v", part)
		}
		if text, ok := part["text"].(string); ok {
			joined.WriteString(text)
			joined.WriteByte('\n')
		}
	}
	all := joined.String()
	for _, want := range []string{
		txt.ID, "hello.txt", "secret-text-token-42", store.AttachmentPath(txt),
		pdf.ID, "brief.pdf", "secret-pdf-token-99", store.AttachmentPath(pdf),
		archive.ID, "bundle.zip", "src/main.go",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("owner prompt missing %q:\n%s", want, all)
		}
	}
}

func TestOwnerForwardsFileAttachmentsToThreads(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, err := store.CreateProject(board.Project{Name: "Fennec", Key: "FEN"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "design.pdf")
	if err := os.WriteFile(pdfPath, makeMinimalPDF("design doc", false), 0600); err != nil {
		t.Fatal(err)
	}
	txtPath := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(txtPath, []byte("extra notes"), 0600); err != nil {
		t.Fatal(err)
	}
	pdf, err := store.ImportFile(pdfPath)
	if err != nil {
		t.Fatal(err)
	}
	txt, err := store.ImportFile(txtPath)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := store.PostMainWith(p.ID, "me", "attached", false, []board.Attachment{pdf, txt})
	if err != nil {
		t.Fatal(err)
	}
	given := []int{msg.ID}
	tools := Tools{Store: store, Author: "me", Project: p.ID, Given: &given}

	// Create thread forwarding pdf via "attachments".
	createArgs, _ := json.Marshal(map[string]any{
		"action":      "create",
		"title":       "Review design PDF",
		"body":        "Check the attached PDF.",
		"attachments": []string{pdf.ID},
	})
	if _, err := tools.Call("thread", createArgs); err != nil {
		t.Fatalf("thread create: %v", err)
	}
	req, err := store.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Messages) == 0 || len(req.Messages[0].Attachments) != 1 || req.Messages[0].Attachments[0].ID != pdf.ID {
		t.Fatalf("thread create missing pdf attachment: %+v", req.Messages)
	}

	// Follow up forwarding txt via "attachments".
	followArgs, _ := json.Marshal(map[string]any{
		"action":      "follow_up",
		"ref":         "FEN-1",
		"text":        "Here are the notes too.",
		"attachments": []string{txt.ID},
	})
	if _, err := tools.Call("thread", followArgs); err != nil {
		t.Fatalf("thread follow_up: %v", err)
	}
	req, err = store.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	last := req.Messages[len(req.Messages)-1]
	if len(last.Attachments) != 1 || last.Attachments[0].ID != txt.ID {
		t.Fatalf("thread follow_up missing txt attachment: %+v", last)
	}
}
