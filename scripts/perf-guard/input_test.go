package main

import (
	"encoding/json"
	"image"
	"testing"
)

func TestGlyphMaskRejectsCaretAndUnchangedFrame(t *testing.T) {
	blank := image.NewRGBA(image.Rect(0, 0, 80, 30))
	later := image.NewRGBA(blank.Rect)
	typed := image.NewRGBA(blank.Rect)
	typedLater := image.NewRGBA(blank.Rect)
	for row := 5; row < 20; row++ {
		for column := 10; column < 20; column++ {
			for channel := 0; channel < 3; channel++ {
				typed.Pix[typed.PixOffset(column, row)+channel] = 200
				typedLater.Pix[typedLater.PixOffset(column, row)+channel] = 200
			}
		}
		blank.Pix[blank.PixOffset(3, row)] = 255
		typed.Pix[typed.PixOffset(22, row)] = 255
	}
	mask, err := glyphMask(blank, later, typed, typedLater)
	if err != nil {
		t.Fatal(err)
	}
	if len(mask) != 150 || glyphMatches(blank, typed, mask) || !glyphMatches(typedLater, typed, mask) {
		t.Fatal("glyph/caret discrimination failed")
	}
	if _, err := glyphMask(blank, later, blank, later); err == nil {
		t.Fatal("accepted no input")
	}
	if glyphMatches(typed, typed, nil) {
		t.Fatal("accepted empty mask")
	}
}

func TestFirstVisitFixturePreservesOriginalAndAddsDistinctChannels(t *testing.T) {
	input := []byte(`{"perf_guard":{"project":"a"},"responses":{"/v1/projects":[{"id":"a","name":"Original"}],"/v1/projects/a/main/bare/last/30":{"messages":[{"id":1}]},"/v1/projects/another/main/head":{"next":9}}}`)
	output, err := firstVisitFixture(input, 3)
	if err != nil {
		t.Fatal(err)
	}
	var document struct{ Responses map[string]json.RawMessage }
	if err := json.Unmarshal(output, &document); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "perf-first-0", "perf-first-1", "perf-first-2"} {
		if string(document.Responses["/v1/projects/"+id+"/main/bare/last/30"]) != `{"messages":[{"id":1}]}` {
			t.Fatalf("missing channel %s", id)
		}
	}
	if _, ok := document.Responses["/v1/projects/perf-first-0nother/main/head"]; ok {
		t.Fatal("cloned unrelated prefix")
	}
	if _, err := firstVisitFixture(output, 1); err == nil {
		t.Fatal("accepted reused first-visit ids")
	}
}
