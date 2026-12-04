package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

type attachmentSyncProbe struct {
	calls int
	sizes []int
}

func (p *attachmentSyncProbe) call(_ context.Context, _, _ string, body any) (json.RawMessage, error) {
	p.calls++
	p.sizes = append(p.sizes, len(body.(board.AttachmentChunk).Data))
	if p.calls == 1 {
		return nil, context.DeadlineExceeded
	}
	return json.RawMessage(`{}`), nil
}

func TestAttachmentSyncMakesBoundedProgressPastFailedUpload(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	im := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	var seed uint32 = 7
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			seed = seed*1664525 + 1013904223
			im.SetNRGBA(x, y, color.NRGBA{uint8(seed), uint8(seed >> 8), uint8(seed >> 16), 255})
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, im); err != nil {
		t.Fatal(err)
	}
	a, err := store.SaveAttachment(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	probe := &attachmentSyncProbe{}
	err = syncBoardAttachments(context.Background(), probe, store, []board.MissingAttachment{{Attachment: a}, {Attachment: a, Offset: 32 << 10}}, nil)
	if !errors.Is(err, context.DeadlineExceeded) || probe.calls != 2 {
		t.Fatalf("failed upload starved later images: %d %v", probe.calls, err)
	}
	for _, size := range probe.sizes {
		if size != 32<<10 {
			t.Fatalf("chunk too large: %d", size)
		}
	}
}

// pullProbe serves the cloud's chunks of the given attachments, and after
// `serve` chunks waits out the exchange's image time, as a slow link does.
type pullProbe struct {
	cloud board.Store
	serve int
	calls int
}

func (p *pullProbe) call(ctx context.Context, _, path string, _ any) (json.RawMessage, error) {
	p.calls++
	if p.calls > p.serve {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	var id string
	var offset int64
	if _, err := fmt.Sscanf(strings.ReplaceAll(strings.TrimPrefix(path, "/v1/attachments/"), "/", " "), "%s %d", &id, &offset); err != nil {
		return nil, err
	}
	chunk, err := p.cloud.ReadAttachmentChunkSize(id, offset, 256<<10)
	if err != nil {
		return nil, err
	}
	return json.Marshal(chunk)
}

func pullFixture(t *testing.T) (board.Store, []board.MissingAttachment) {
	t.Helper()
	cloud := board.Store{Home: t.TempDir()}
	var missing []board.MissingAttachment
	for i := 0; i < 2; i++ {
		im := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		im.SetNRGBA(0, 0, color.NRGBA{uint8(i), 1, 2, 255})
		var data bytes.Buffer
		if err := png.Encode(&data, im); err != nil {
			t.Fatal(err)
		}
		a, err := cloud.SaveAttachment(data.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		missing = append(missing, board.MissingAttachment{Attachment: a})
	}
	return cloud, missing
}

// FEN-581: a new Mac pulling a large image backlog ran out of each
// exchange's image time and the whole sync counted as failing ("Offline"),
// though images were landing. Progress keeps the exchange healthy.
func TestImagePullOutOfTimeAfterProgressIsNotAFailure(t *testing.T) {
	cloud, missing := pullFixture(t)
	mac := board.Store{Home: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	probe := &pullProbe{cloud: cloud, serve: 1}
	if err := syncBoardAttachments(ctx, probe, mac, nil, missing); err != nil {
		t.Fatalf("an image landed, yet the exchange failed: %v", err)
	}
	if probe.calls != 2 {
		t.Fatalf("calls = %d", probe.calls)
	}
}

func TestImagePullWithoutProgressStillFails(t *testing.T) {
	cloud, missing := pullFixture(t)
	mac := board.Store{Home: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := syncBoardAttachments(ctx, &pullProbe{cloud: cloud}, mac, nil, missing); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a link that moved nothing must still fail: %v", err)
	}
}

// FEN-587: historical attachments drain in the background via attachmentPuller
// without blocking metadata/event sync, and stop() cleanly joins the goroutine.
func TestAttachmentPullerDrainsInBackground(t *testing.T) {
	cloud := board.Store{Home: t.TempDir(), Role: "cloud"}
	mac := board.Store{Home: t.TempDir(), Role: "local"}
	p, err := cloud.CreateProject(board.Project{Name: "Backfill"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := cloud.SaveFile("bg.txt", "text/plain", []byte("background image bytes"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.CreateRequestWith(p.ID, "me", "With file", "body", []board.Attachment{a}, board.Choice{}); err != nil {
		t.Fatal(err)
	}
	out, err := cloud.Sync(board.Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mac.Sync(out); err != nil {
		t.Fatal(err)
	}
	if len(mac.MissingAttachments()) != 1 {
		t.Fatalf("expected 1 missing attachment before pull, got %d", len(mac.MissingAttachments()))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	puller := newAttachmentPuller(ctx)
	probe := &pullProbe{cloud: cloud, serve: 10}
	puller.wake(ctx, probe, mac)
	deadline := time.Now().Add(5 * time.Second)
	for len(mac.MissingAttachments()) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	puller.stop()
	if len(mac.MissingAttachments()) != 0 {
		t.Fatalf("expected background puller to drain attachment, still missing %d", len(mac.MissingAttachments()))
	}
}
