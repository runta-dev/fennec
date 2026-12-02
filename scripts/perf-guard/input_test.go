package main

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"io"
	"net"
	"path/filepath"
	"testing"
)

func TestFramebufferCaptureAssemblesRequestedPixels(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	probe := &framebuffer{Conn: client, pixels: image.NewRGBA(image.Rect(0, 0, 8, 8))}
	region := image.Rect(2, 3, 4, 5)
	errors := make(chan error, 1)
	go func() {
		request := make([]byte, 10)
		if _, err := io.ReadFull(server, request); err != nil {
			errors <- err
			return
		}
		header := []byte{0, 0, 0, 1, 0, 2, 0, 3, 0, 2, 0, 2, 0, 0, 0, 0}
		pixels := []byte{10, 20, 30, 0, 40, 50, 60, 0, 70, 80, 90, 0, 100, 110, 120, 0}
		_, err := server.Write(append(header, pixels...))
		errors <- err
	}()
	frame, err := probe.capture(region)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-errors; err != nil {
		t.Fatal(err)
	}
	if frame.Rect != region || frame.RGBAAt(2, 3).R != 10 || frame.RGBAAt(3, 4).B != 120 || frame.RGBAAt(2, 3).A != 255 {
		t.Fatalf("incorrect captured pixels: %v", frame)
	}
}

func TestFramebufferRejectsOutOfBoundsServerRect(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	probe := &framebuffer{Conn: client, pixels: image.NewRGBA(image.Rect(0, 0, 8, 8))}
	go func() {
		io.CopyN(io.Discard, server, 10)
		header := make([]byte, 16)
		binary.BigEndian.PutUint16(header[2:], 1)
		binary.BigEndian.PutUint16(header[8:], 9)
		binary.BigEndian.PutUint16(header[10:], 9)
		server.Write(header)
	}()
	if _, err := probe.capture(image.Rect(0, 0, 8, 8)); err == nil {
		t.Fatal("accepted invalid rectangle")
	}
}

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

func TestSystemInputGuardRejectsMissingAndOverBudget(t *testing.T) {
	for _, test := range []struct {
		name   string
		values []float64
		kind   string
	}{
		{"missing", nil, "missing"},
		{"slow", []float64{110, 110, 110}, "budget"},
		{"good", []float64{20, 30, 40}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			metrics := map[string][]float64{}
			if test.values != nil {
				metrics["desktop.system_input_to_pixels_ms"] = test.values
			}
			results := filepath.Join(dir, "results")
			judge([]string{"-results", results, "-source", "test", writeReport(t, dir, "input.json", metrics)})
			_, run := latest(t, results)
			kind := ""
			for _, failure := range run.Failed {
				if failure.Metric == "desktop.system_input_to_pixels_ms" {
					kind = failure.Kind
				}
			}
			if kind != test.kind {
				t.Fatalf("got %q, want %q", kind, test.kind)
			}
		})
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

func TestFirstVisitMetricsRequireCompleteUncachedRun(t *testing.T) {
	sample := map[string]any{"operation": "open_first", "cached": false, "milliseconds": float64(30)}
	report := map[string]any{"samples": []any{sample}}
	metric := "desktop.open_channel_first_ms"
	if len(desktopMetrics(report)[metric]) != 0 {
		t.Fatal("accepted partial run")
	}
	report["first_visit_complete"] = true
	if len(desktopMetrics(report)[metric]) != 1 {
		t.Fatal("rejected completed first visit")
	}
	sample["cached"] = true
	if len(desktopMetrics(report)[metric]) != 0 {
		t.Fatal("accepted cache hit")
	}
}
