package board

import (
	"bytes"
	"math/rand"
	"os"
	"testing"

	"fennec/internal/proptest"
)

// However inline images and plain messages mix in a channel, reading it
// leaves no thumbnail in the channel file while the UI view still shows every
// image's thumbnail.
func TestPropertyChannelThumbnailsLiveOutsideChannelFile(t *testing.T) {
	fixture := attachmentFixture(t)
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		attachment, err := store.SaveAttachment(fixture)
		if err != nil {
			t.Fatal(err)
		}
		var channel MainChannel
		images := 0
		for id := 1; id <= 1+r.Intn(5); id++ {
			message := MainMessage{ID: id, Author: "person", Body: proptest.Word(r, 8)}
			if images == 0 || r.Intn(2) == 0 {
				message.Attachments = []Attachment{attachment}
				images++
			}
			channel.Messages = append(channel.Messages, message)
			channel.Next = id + 1
		}
		if err := writeJSON(store.mainPath("p1"), channel); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < r.Intn(3); i++ {
			if _, err := store.PostMain("p1", "person", proptest.Word(r, 8), false); err != nil {
				t.Fatal(err)
			}
		}
		read, err := store.Main("p1")
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := os.ReadFile(store.mainPath("p1"))
		if err != nil || bytes.Contains(encoded, []byte(attachment.Thumbnail)) {
			t.Fatalf("channel file keeps an inline thumbnail (%d images): %v", images, err)
		}
		shown := 0
		for _, message := range store.MainForUI(read).Messages {
			for _, a := range message.Attachments {
				if a.Thumbnail != attachment.Thumbnail {
					t.Fatalf("message %d lost its thumbnail", message.ID)
				}
				shown++
			}
		}
		if shown != images {
			t.Fatalf("UI view shows %d images, want %d", shown, images)
		}
	})
}
