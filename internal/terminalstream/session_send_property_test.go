package terminalstream

import (
	"bufio"
	"bytes"
	"encoding/json"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

type propertyFrameSink struct{ bytes.Buffer }

func (*propertyFrameSink) Close() error { return nil }

// A session forwards every control frame a viewer may send, including "view"
// whenever the cloud holds views, under its own stream ID, and refuses only
// unknown types or unsupported image pastes.
func TestPropertySessionSendForwardsViewerControlFrames(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		viewHold, imagePaste := r.Intn(2) == 0, r.Intn(2) == 0
		sink := &propertyFrameSink{}
		transport := &Transport{capabilities: map[string]bool{CapabilityViewHold: viewHold, CapabilityImagePaste: imagePaste}, input: sink}
		defer func() {
			if transport.stopWrites != nil {
				transport.stopWrites()
			}
		}()
		id := proptest.Word(r, 32)
		session := &Session{transport: transport, id: id, events: newMailbox()}
		var want []string
		for i := 1 + r.Intn(12); i > 0; i-- {
			kind := proptest.Pick(r, "input", "focus", "credit", "resize", "view", "view", "image", "hook_reply", "close", "x-"+proptest.Word(r, 6))
			err := session.Send(Frame{Type: kind, ID: proptest.Word(r, 8), Hidden: r.Intn(2) == 0})
			refused := kind == "image" && !imagePaste || kind[0] == 'x'
			if refused != (err != nil) {
				t.Fatalf("Send(%q) with view hold %v, image paste %v: %v", kind, viewHold, imagePaste, err)
			}
			if !refused && (kind != "view" || viewHold) {
				want = append(want, kind)
			}
		}
		var got []string
		scanner := bufio.NewScanner(bytes.NewReader(sink.Bytes()))
		for scanner.Scan() {
			var frame Frame
			if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
				t.Fatal(err)
			}
			if frame.ID != id {
				t.Fatalf("frame %q sent as stream %q, want %q", frame.Type, frame.ID, id)
			}
			got = append(got, frame.Type)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("forwarded %q, want %q", got, want)
		}
	})
}
