package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var combinedMetrics = regexp.MustCompile(`agent enable: agent=([^ ]+) stage=(sync_and_configure|cloud_segments).*?timings_ms=(map\[[^\]]*\])`)

type frameEvent struct {
	Phase    string  `json:"phase"`
	Attempt  string  `json:"attempt"`
	At       float64 `json:"at_ms"`
	Received float64 `json:"received_ms"`
}

func frames(path string, offset int) []frameEvent {
	raw, _ := os.ReadFile(path)
	if len(raw) < offset {
		return nil
	}
	var result []frameEvent
	for _, line := range strings.Split(string(raw[offset:]), "\n") {
		var e frameEvent
		if json.Unmarshal([]byte(line), &e) == nil {
			result = append(result, e)
		}
	}
	return result
}

const axHelpers = `const p=Application('System Events').processes.byName('Fennec');
function find(x,role,name,d){if(d>14)return null;try{if(x.role()===role&&x.name()===name)return x;for(const c of x.uiElements()){const r=find(c,role,name,d+1);if(r)return r;}}catch(e){}return null;}
function item(role,name){for(const w of p.windows()){const r=find(w,role,name,0);if(r)return r;}return null;}
function press(role,name){const x=item(role,name);if(!x)throw Error('missing '+name);x.actions.byName('AXPress').perform();}
`

func ax(script string) error {
	out, err := exec.Command("osascript", "-l", "JavaScript", "-e", axHelpers+script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("AX: %s", out)
	}
	return nil
}
func fileSize(path string) int { raw, _ := os.ReadFile(path); return len(raw) }
func runSeries(n int, label string, timeout time.Duration, enc *json.Encoder) error {
	path := filepath.Join(os.Getenv("HOME"), ".config/fennec/logs/onboarding-benchmark.jsonl")
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".config/fennec/benchmark-onboarding")); err != nil {
		return fmt.Errorf("enable local benchmark marker before launching the instrumented app")
	}
	var samples []float64
	for i := 0; i < n; i++ {
		offset := fileSize(path)
		// Only preparation uses AX traversal. Confirm-to-frame timestamps below
		// come from the app itself, so AX enumeration is not added to that interval.
		err := ax(`if(!p.windows().length)p.menuBars[1].menuBarItems[0].actions.byName('AXPress').perform();
if(item('AXButton','Agents 1'))press('AXButton','Agents 1');else if(item('AXButton','Agents 0'))press('AXButton','Agents 0');
if(item('AXButton','Codex CLI Cloud computer')){if(!item('AXCheckBox','Run in cloud'))press('AXButton','Codex CLI Cloud computer');
if(item('AXCheckBox','Run in cloud').value()===1){press('AXCheckBox','Run in cloud');const c=item('AXCheckBox','Remove Codex CLI model provider credentials from your cloud computer');if(!c)throw Error('missing remove checkbox');if(c.value()===1)c.actions.byName('AXPress').perform();if(c.value()!==0)throw Error('must retain credentials');press('AXButton','Confirm');}}
`)
		if err != nil {
			return err
		}
		// Wait for step 2 to render; no timing claim is made from this setup wait.
		deadline := time.Now().Add(timeout)
		found := false
		for time.Now().Before(deadline) {
			for _, e := range frames(path, offset) {
				if e.Phase == "choice_paint_upper" || e.Phase == "configuring_paint_upper" {
					found = true
				}
			}
			if found {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !found {
			return fmt.Errorf("step 2 not observed; show Get started and leave the screen unlocked")
		}
		time.Sleep(time.Second) // a fixed pre-click observation interval in both versions
		if err := ax(`press('AXButton','Codex CLI');`); err != nil {
			return err
		}
		logPath := filepath.Join(os.Getenv("HOME"), ".config/fennec/logs/fennec-"+time.Now().Format("2006-01-02")+".log")
		logOffset := fileSize(logPath)
		clickStart := time.Now()
		if err := ax(`press('AXButton','Confirm');`); err != nil {
			return err
		}
		clickReturn := time.Now()
		var events []frameEvent
		var confirm, end float64
		deadline = time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			events = frames(path, offset)
			for _, e := range events {
				if e.Phase == "confirm" {
					confirm = e.At
				}
				if e.Phase == "step3_paint_upper" && confirm > 0 && e.At > confirm {
					end = e.At
				}
			}
			if end > 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if end == 0 {
			enc.Encode(map[string]any{"kind": "failed_sample", "sample": i + 1, "events": events})
			return fmt.Errorf("no step-three paint after Confirm")
		}
		samples = append(samples, end-confirm)
		stages := map[string]float64{}
		var busyStart float64
		var busyTotal float64
		var busyCensored bool
		for _, e := range events {
			if e.Phase == "configuring_paint_upper" && e.At < confirm {
				busyStart = e.At
			}
			if e.Phase == "configuring_end_paint_upper" && busyStart > 0 {
				busyTotal += e.At - busyStart
				busyStart = 0
			}
			if e.At >= confirm {
				stages[e.Phase] = e.At - confirm
			}
		}
		if busyStart > 0 {
			busyCensored = true
		}
		enc.Encode(map[string]any{"kind": "frame_sample", "label": label, "sample": i + 1, "confirm_to_step3_paint_upper_ms": end - confirm, "preconfirm_configuring_visible_ms": busyTotal, "preconfirm_censored": busyCensored, "phases_from_confirm_ms": stages, "ax_command_ms": clickReturn.Sub(clickStart).Seconds() * 1000, "observation_complete_epoch_ms": float64(time.Now().UnixMicro()) / 1000, "events": events})
		raw, _ := os.ReadFile(logPath)
		if len(raw) >= logOffset {
			for _, line := range strings.Split(string(raw[logOffset:]), "\n") {
				if m := combinedMetrics.FindStringSubmatch(line); m != nil {
					enc.Encode(map[string]any{"kind": "backend_transport", "sample": i + 1, "stage": m[2], "timings_ms": m[3]})
				}
				if m := phase.FindStringSubmatch(line); m != nil && m[1] == "codex" {
					enc.Encode(map[string]any{"kind": "backend_phase", "sample": i + 1, "stage": m[2], "elapsed_ms": m[3]})
				}
				if m := syncPhase.FindStringSubmatch(line); m != nil {
					enc.Encode(map[string]any{"kind": "backend_transport", "sample": i + 1, "timings_ms": m[2]})
				}
			}
		}
	}
	sort.Float64s(samples)
	enc.Encode(map[string]any{"kind": "summary", "samples": n, "median_confirm_to_step3_paint_upper_ms": (samples[(n-1)/2] + samples[n/2]) / 2, "sorted_ms": samples})
	return nil
}
