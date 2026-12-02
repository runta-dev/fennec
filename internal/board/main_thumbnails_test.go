package board

import (
	"bytes"
	"os"
	"sync"
	"testing"
)

func legacyImageChannel(t *testing.T, store Store) Attachment {
	t.Helper()
	attachment, err := store.SaveAttachment(attachmentFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	channel := MainChannel{Next: 2, Messages: []MainMessage{{ID: 1, Author: "person", Body: "screenshot", Attachments: []Attachment{attachment}}}}
	if err := writeJSON(store.mainPath("p1"), channel); err != nil {
		t.Fatal(err)
	}
	return attachment
}

func TestMainMigratesThumbnailsWithoutOriginal(t *testing.T) {
	store := testStore(t)
	attachment := legacyImageChannel(t, store)
	if err := store.ImportMainArchive("p1"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(store.AttachmentPath(attachment)); err != nil {
		t.Fatal(err)
	}
	channel, err := store.Main("p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(channel.Messages) != 1 || channel.Messages[0].Attachments[0].Thumbnail != "" {
		t.Fatal("migration did not return an image reference")
	}
	encoded, err := os.ReadFile(store.mainPath("p1"))
	if err != nil || bytes.Contains(encoded, []byte(attachment.Thumbnail)) {
		t.Fatalf("thumbnail remains in channel: %v", err)
	}
	thumbnails, err := store.MainThumbnails("p1", []int{1})
	if err != nil || thumbnails[attachment.ID] != attachment.Thumbnail {
		t.Fatalf("legacy image lost: %v", err)
	}
	if err := os.Remove(store.thumbnailPath(attachment.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Main("p1"); err != nil {
		t.Fatalf("owner read depends on image data: %v", err)
	}
}

func TestMainMigrationFailureKeepsInlineImage(t *testing.T) {
	store := testStore(t)
	attachment := legacyImageChannel(t, store)
	before, err := os.ReadFile(store.mainPath("p1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.thumbnailPath(attachment.ID), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Main("p1"); err == nil {
		t.Fatal("migration accepted a failed thumbnail write")
	}
	after, err := os.ReadFile(store.mainPath("p1"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("failed migration changed the channel: %v", err)
	}
	if err := os.Remove(store.thumbnailPath(attachment.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Main("p1"); err != nil {
		t.Fatalf("migration cannot resume: %v", err)
	}
}

func TestMainMigrationSerializesWithPosts(t *testing.T) {
	store := testStore(t)
	attachment := legacyImageChannel(t, store)
	var workers sync.WaitGroup
	for index := 0; index < 8; index++ {
		workers.Go(func() {
			if _, err := store.Main("p1"); err != nil {
				t.Error(err)
			}
			if _, err := store.PostMainWith("p1", "person", "new screenshot", false, []Attachment{attachment}); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	channel, err := store.Main("p1")
	if err != nil || len(channel.Messages) != 9 {
		t.Fatalf("concurrent post lost: %d messages, %v", len(channel.Messages), err)
	}
	for _, message := range store.MainForUI(channel).Messages {
		if len(message.Attachments) != 1 || message.Attachments[0].Thumbnail != attachment.Thumbnail {
			t.Fatalf("image lost in message %d", message.ID)
		}
	}
}
