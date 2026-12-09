// Command benchmark-configuring-models records the actual menu-bar Confirm
// path on macOS, or extracts phase samples from an existing daemon log.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

var phase = regexp.MustCompile(`(?:agent enable: agent=([^ ]+) stage=([^ ]+).*?elapsed_ms=([0-9]+)|session preparation stage=([^ ]+) elapsed_ms=([0-9]+)|session preparation agent=([^ ]+) step=([^ ]+) elapsed_ms=([0-9]+))`)
var syncPhase = regexp.MustCompile(`agent enable: agent=([^ ]+) stage=credential_sync timings_ms=(map\[[^\]]*\]) error_kind=([^ ]*)`)

func main() {
	logPath := flag.String("log", "", "daemon log to extract (only timing fields are emitted)")
	click := flag.Bool("click-confirm", false, "press an already-open Get started Confirm dialog and wait for rendered 2 / 3; imports the selected agent's credentials")
	label := flag.String("label", "", "version/commit and workload label")
	timeout := flag.Duration("timeout", 60*time.Second, "rendered UI timeout")
	repeat := flag.Int("repeat", 0, "run N real Codex enable clicks using opt-in WebView frame timestamps; cycles Run in cloud with credentials retained")
	summary := flag.String("summarize", "", "summarize recorded WebView frame samples, including configuration-message visibility")
	flag.Parse()
	enc := json.NewEncoder(os.Stdout)
	enc.Encode(map[string]any{"kind": "provenance", "time": time.Now().Format(time.RFC3339Nano), "label": *label, "location": "unknown", "network": "unknown", "destination": "unknown", "region": "unknown"})
	if *summary != "" {
		if err := summarizeFrames(*summary, enc); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *repeat > 0 {
		if err := runSeries(*repeat, *label, *timeout, enc); err != nil {
			enc.Encode(map[string]any{"kind": "error", "error": err.Error()})
			os.Exit(1)
		}
		return
	}
	offset := int64(0)
	if *logPath == "" && *click {
		*logPath = filepath.Join(os.Getenv("HOME"), ".config/fennec/logs/fennec-"+time.Now().Format("2006-01-02")+".log")
	}
	if *click {
		if st, err := os.Stat(*logPath); err == nil {
			offset = st.Size()
		}
		// AX traversal is deliberately included in the measurement. It is a
		// conservative UI observation, not a sub-frame paint measurement.
		script := fmt.Sprintf(`const p=Application('System Events').processes.byName('Fennec');
function find(x,role,name,d){if(d>14)return null;try{if(x.role()===role&&x.name()===name)return x;for(const c of x.uiElements()){const r=find(c,role,name,d+1);if(r)return r;}}catch(e){}return null;}
function panel(role,name){for(const w of p.windows()){const r=find(w,role,name,0);if(r)return r;}return null;}
const button=panel('AXButton','Confirm');if(!button)throw Error('Open the Get started agent confirmation dialog first');
const start=Date.now();button.actions.byName('AXPress').perform();let ready=false;while(Date.now()-start<%d){if(panel('AXStaticText','2 / 3')){ready=true;break;}delay(0.05);}
JSON.stringify({kind:'rendered_ui',elapsed_ms:Date.now()-start,ready:ready,boundary:'Confirm AXPress to observed Get started 2 / 3'});`, timeout.Milliseconds())
		out, err := exec.Command("osascript", "-l", "JavaScript", "-e", script).CombinedOutput()
		if err != nil {
			enc.Encode(map[string]any{"kind": "error", "error": string(out)})
			os.Exit(1)
		}
		var result map[string]any
		if json.Unmarshal(out, &result) != nil {
			fmt.Fprintln(os.Stderr, "invalid UI measurement")
			os.Exit(1)
		}
		enc.Encode(result)
		if result["ready"] != true {
			os.Exit(1)
		}
	}
	if *logPath == "" {
		fmt.Fprintln(os.Stderr, "provide -log or -click-confirm")
		os.Exit(2)
	}
	f, err := os.Open(*logPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	f.Seek(offset, 0)
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 1024*1024)
	for scan.Scan() {
		line := scan.Text()
		stamp := ""
		if len(line) >= 26 {
			stamp = line[:26]
		}
		if m := phase.FindStringSubmatch(line); m != nil {
			agent, stage, elapsed := m[1], m[2], m[3]
			if m[4] != "" {
				stage, elapsed = m[4], m[5]
			}
			if m[6] != "" {
				agent, stage, elapsed = m[6], m[7], m[8]
			}
			enc.Encode(map[string]any{"kind": "phase", "log_time": stamp, "agent": agent, "stage": stage, "elapsed_ms": elapsed})
		}
		if m := syncPhase.FindStringSubmatch(line); m != nil {
			enc.Encode(map[string]any{"kind": "transport", "log_time": stamp, "agent": m[1], "stage": "credential_sync", "timings_ms": m[2], "error_kind": m[3]})
		}
	}
	if err := scan.Err(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
