package threadscheduler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/board"
)

// TestSendRequestStagesLargeFileIntactAndReferencesIt covers the shared
// SendRequest path used by both CloudExecutor and the local/Mac executor.
func TestSendRequestStagesLargeFileIntactAndReferencesIt(t *testing.T) {
	store := board.Store{Home: t.TempDir(), RunID: board.RunIDs("attach-fox")}
	workspace := t.TempDir()
	source := filepath.Join(t.TempDir(), "review.bin")
	payload := make([]byte, 200<<10)
	for i := range payload {
		payload[i] = byte((i*17 + 3) % 251)
	}
	if err := os.WriteFile(source, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	wantID := hex.EncodeToString(sum[:])
	attachment, err := store.ImportFileNamed(source, "review.bin")
	if err != nil {
		t.Fatal(err)
	}
	if attachment.ID != wantID || attachment.Size != int64(len(payload)) {
		t.Fatalf("import mismatch: %+v", attachment)
	}
	project, err := store.CreateProject(board.Project{Name: "Attach"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequestWith(project.ID, "me", "Review large input", "please review the attached file", []board.Attachment{attachment}, board.Choice{Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	var sent string
	query := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		args := params.(map[string]any)
		switch method {
		case "terminal.put":
			data := args["data"].([]byte)
			name := args["name"].(string)
			dir := filepath.Join(workspace, ".fen", "attachments")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"path": path, "bytes": int64(len(data))})
		case "terminal.send":
			sent = args["text"].(string)
			return json.RawMessage(`{"started":true}`), nil
		}
		return nil, errors.New("unexpected " + method)
	}
	prompt := "please review the attached file"
	if err := SendRequest(context.Background(), store, query, "t-cloud-or-local", request, prompt); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(workspace, ".fen", "attachments", attachment.ID[:12]+"-"+attachment.Name)
	got, err := os.ReadFile(staged)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("staged bytes differ from source")
	}
	gotSum := sha256.Sum256(got)
	if hex.EncodeToString(gotSum[:]) != wantID {
		t.Fatal("staged sha256 differs")
	}
	if !strings.Contains(sent, "Attached file(s) staged for you (read the full content from disk, it is not in this message):") {
		t.Fatalf("missing reference line: %q", sent)
	}
	if !strings.Contains(sent, staged) {
		t.Fatalf("missing staged path: %q", sent)
	}
	if !strings.HasSuffix(sent, prompt) {
		t.Fatalf("prompt not preserved: %q", sent)
	}
}

func TestSendRequestRefusesTamperedAttachmentOriginal(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	path := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(path, []byte("trusted"), 0o644); err != nil {
		t.Fatal(err)
	}
	attachment, err := store.ImportFileNamed(path, "doc.txt")
	if err != nil {
		t.Fatal(err)
	}
	// Same length so HasAttachment still finds the file; sha256 must fail.
	if err := os.WriteFile(store.AttachmentPath(attachment), []byte("XXXXXXX"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := board.Request{
		Session:  "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Messages: []board.Message{{Attachments: []board.Attachment{attachment}}},
	}
	err = SendRequest(context.Background(), store, func(context.Context, string, any) (json.RawMessage, error) {
		t.Fatal("tampered original reached terminal.put")
		return nil, nil
	}, "t1", request, "prompt")
	if err == nil || !strings.Contains(err.Error(), "integrity") {
		t.Fatalf("expected integrity refusal, got %v", err)
	}

	missingStore := board.Store{Home: t.TempDir()}
	missingPath := filepath.Join(t.TempDir(), "gone.txt")
	if err := os.WriteFile(missingPath, []byte("present"), 0o644); err != nil {
		t.Fatal(err)
	}
	missingAttachment, err := missingStore.ImportFileNamed(missingPath, "gone.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(missingStore.AttachmentPath(missingAttachment)); err != nil {
		t.Fatal(err)
	}
	missingRequest := board.Request{
		Session:  "dddddddddddddddddddddddddddddddd",
		Messages: []board.Message{{Attachments: []board.Attachment{missingAttachment}}},
	}
	err = SendRequest(context.Background(), missingStore, func(context.Context, string, any) (json.RawMessage, error) {
		t.Fatal("missing original reached terminal.put")
		return nil, nil
	}, "t1", missingRequest, "prompt")
	if err == nil {
		t.Fatal("missing original was staged")
	}
}

func TestSendRequestImageAttachmentKeepsBarePathPaste(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	var pngBytes bytes.Buffer
	png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	attachment, err := store.SaveAttachment(pngBytes.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	request := board.Request{
		Session:  "cccccccccccccccccccccccccccccccc",
		Messages: []board.Message{{Attachments: []board.Attachment{attachment}}},
	}
	var sent string
	query := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		args := params.(map[string]any)
		switch method {
		case "terminal.put":
			return json.Marshal(map[string]any{"path": "/tmp/shot.png", "bytes": attachment.Size})
		case "terminal.send":
			sent = args["text"].(string)
			return json.RawMessage(`{"started":true}`), nil
		}
		return nil, errors.New("unexpected")
	}
	if err := SendRequest(context.Background(), store, query, "t1", request, "Inspect the screenshot"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sent, "Attached file(s) staged for you") {
		t.Fatalf("image paste gained a file reference line: %q", sent)
	}
	if !strings.HasPrefix(sent, "/tmp/shot.png ") || !strings.Contains(sent, "Inspect the screenshot") {
		t.Fatalf("image paste format changed: %q", sent)
	}
}
