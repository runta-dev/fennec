package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

func summarizeFrames(path string, enc *json.Encoder) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 1024*1024)
	var visible, complete, presentation, bridge []float64
	for scan.Scan() {
		var sample struct {
			Kind   string       `json:"kind"`
			Sample int          `json:"sample"`
			Events []frameEvent `json:"events"`
		}
		if json.Unmarshal(scan.Bytes(), &sample) != nil || sample.Kind != "frame_sample" {
			continue
		}
		var start, busy, visibleMS float64
		var reply, dom, end, received float64
		for _, e := range sample.Events {
			switch e.Phase {
			case "confirm":
				start = e.At
			case "bridge_receive":
				received = e.At
			case "configuring_paint_upper":
				busy = e.At
			case "configuring_end_paint_upper":
				if busy > 0 {
					visibleMS += e.At - busy
					busy = 0
				}
			case "enable_reply":
				reply = e.At
			case "step3_dom":
				dom = e.At
			case "step3_paint_upper":
				end = e.At
			}
		}
		if start == 0 || end == 0 || busy != 0 {
			return fmt.Errorf("sample %d is incomplete", sample.Sample)
		}
		visible = append(visible, visibleMS)
		complete = append(complete, end-start)
		presentation = append(presentation, end-reply)
		bridge = append(bridge, received-start)
		enc.Encode(map[string]any{"sample": sample.Sample, "configuring_visible_ms": visibleMS, "confirm_to_step3_paint_upper_ms": end - start, "bridge_ms": received - start, "native_request_ms": reply - received, "reply_to_step3_dom_ms": dom - reply, "dom_to_paint_upper_ms": end - dom})
	}
	if len(complete) == 0 {
		return fmt.Errorf("no completed WebView samples")
	}
	median := func(xs []float64) float64 { sort.Float64s(xs); return (xs[(len(xs)-1)/2] + xs[len(xs)/2]) / 2 }
	enc.Encode(map[string]any{"kind": "frame_summary", "samples": len(complete), "median_configuring_visible_ms": median(visible), "median_confirm_to_step3_paint_upper_ms": median(complete), "median_reply_to_paint_upper_ms": median(presentation), "median_bridge_ms": median(bridge)})
	return scan.Err()
}
