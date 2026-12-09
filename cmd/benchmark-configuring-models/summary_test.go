package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSummaryKeepsVisibilitySeparateFromConfirmedCompletion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "samples.jsonl")
	raw := `{"kind":"frame_sample","sample":1,"events":[{"phase":"confirm","at_ms":100},{"phase":"bridge_receive","at_ms":102},{"phase":"configuring_paint_upper","at_ms":120},{"phase":"enable_reply","at_ms":300},{"phase":"configuring_end_paint_upper","at_ms":320},{"phase":"step3_dom","at_ms":400},{"phase":"step3_paint_upper","at_ms":416}]}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := summarizeFrames(path, json.NewEncoder(&out)); err != nil {
		t.Fatal(err)
	}
	var row map[string]float64
	if err := json.NewDecoder(&out).Decode(&row); err != nil {
		t.Fatal(err)
	}
	if row["configuring_visible_ms"] != 200 || row["confirm_to_step3_paint_upper_ms"] != 316 || row["reply_to_step3_dom_ms"] != 100 || row["dom_to_paint_upper_ms"] != 16 {
		t.Fatal(row)
	}
}
func TestSummaryRejectsMissingCompletion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "samples.jsonl")
	os.WriteFile(path, []byte(`{"kind":"frame_sample","sample":1,"events":[{"phase":"confirm","at_ms":100}]}`), 0600)
	var out bytes.Buffer
	if summarizeFrames(path, json.NewEncoder(&out)) == nil {
		t.Fatal("incomplete sample counted")
	}
}
