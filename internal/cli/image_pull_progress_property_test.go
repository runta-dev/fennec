package cli

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// When an exchange's image time runs out, the pull fails only if no chunk
// landed; any progress ends the pull quietly with every landed image kept.
func TestPropertyImagePullOutOfTimeFailsOnlyWithoutProgress(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		cloud, mac := board.Store{Home: t.TempDir()}, board.Store{Home: t.TempDir()}
		var missing []board.MissingAttachment
		for i := range 1 + r.Intn(4) {
			size := 1 + r.Intn(12)
			im := image.NewNRGBA(image.Rect(0, 0, size, size))
			im.SetNRGBA(0, 0, color.NRGBA{uint8(i), uint8(r.Intn(256)), uint8(r.Intn(256)), 255})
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
		served := r.Intn(len(missing) + 2)
		if len(missing) > 1 && r.Intn(2) == 0 {
			served = 1 + r.Intn(len(missing)-1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Millisecond)
		defer cancel()
		probe := &pullProbe{cloud: cloud, serve: served}
		err := syncBoardAttachments(ctx, probe, mac, nil, missing)
		landed := min(served, len(missing))
		if landed == 0 {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("%d images, none served: err %v", len(missing), err)
			}
		} else if err != nil {
			t.Fatalf("%d images, %d served: the exchange failed: %v", len(missing), served, err)
		}
		if want := min(served+1, len(missing)); probe.calls != want {
			t.Fatalf("%d images, %d served: %d calls, want %d", len(missing), served, probe.calls, want)
		}
		for i, m := range missing[:landed] {
			if _, err := mac.ReadAttachmentChunkSize(m.Attachment.ID, 0, 256<<10); err != nil {
				t.Fatalf("image %d of %d landed but is not kept: %v", i, len(missing), err)
			}
		}
	})
}
