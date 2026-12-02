package main

import (
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var shot, browser, project, output string

type result struct {
	Surface         bool      `json:"surface"`
	Responder       string    `json:"responder"`
	Before          int       `json:"frontmost_before"`
	After           int       `json:"frontmost_after"`
	ClipboardBefore int       `json:"clipboard_before"`
	ClipboardAfter  int       `json:"clipboard_after"`
	Bounds          []float64 `json:"bounds"`
	Container       []float64 `json:"container"`
	WebFrame        []float64 `json:"web_frame"`
	Hidden          bool      `json:"container_hidden"`
	Parent          string    `json:"web_parent"`
	LayerZ          float64   `json:"layer_z"`
	MaskActive      bool      `json:"mask_active"`
}
type state struct {
	Input struct {
		Interactive bool   `json:"interactive"`
		ViewOnly    bool   `json:"viewOnly"`
		Captured    bool   `json:"captured"`
		Cursor      string `json:"cursor"`
		Quality     int    `json:"quality"`
	} `json:"input"`
	Connected  bool   `json:"connected"`
	Background string `json:"background"`
	Close      string `json:"close"`
	Latency    struct {
		Samples  []float64 `json:"samples"`
		TimedOut int       `json:"timedOut"`
	} `json:"latency"`
	Canvas struct{ X, Y, Width, Height float64 } `json:"canvas"`
}

func require(ok bool, message string) {
	if !ok {
		panic(message)
	}
}
func request(command string) {
	temporary := shot + ".request.tmp"
	require(os.WriteFile(temporary, []byte(command), 0600) == nil, "write request")
	require(os.Rename(temporary, shot+".request") == nil, "publish request")
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(shot + ".request"); os.IsNotExist(err) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	panic("Desktop did not consume request")
}
func probe(label string, command map[string]any) (result, state) {
	for _, suffix := range []string{".computer-result.json", ".web-state.json"} {
		os.Remove(shot + suffix)
	}
	data, _ := json.Marshal(command)
	require(os.WriteFile(shot+".computer.json", data, 0600) == nil, "write probe")
	request("computer-probe:" + browser)
	var native result
	var web state
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		nativeData, nativeErr := os.ReadFile(shot + ".computer-result.json")
		webData, webErr := os.ReadFile(shot + ".web-state.json")
		if nativeErr == nil && webErr == nil && json.Unmarshal(nativeData, &native) == nil && json.Unmarshal(webData, &web) == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require(native.Surface, label+": native surface missing")
	require(native.Before == native.After, label+": foreground changed")
	require(native.ClipboardBefore == native.ClipboardAfter, label+": general clipboard changed")
	for _, suffix := range []string{".computer-result.json", ".web-state.json", ".native-window.png"} {
		if data, err := os.ReadFile(shot + suffix); err == nil {
			os.WriteFile(filepath.Join(output, label+suffix), data, 0600)
		}
	}
	fmt.Printf("PASS %s responder=%s readonly=%v connected=%v\n", label, native.Responder, web.Input.ViewOnly, web.Connected)
	return native, web
}
func action(label, kind string) (result, state) { return probe(label, map[string]any{"action": kind}) }
func click(label string, x, y float64) (result, state) {
	return probe(label, map[string]any{"action": "click", "x": x, "y": y})
}
func remote(label string, web state, x, y float64) {
	click(label, web.Canvas.X+x*web.Canvas.Width/1280, web.Canvas.Y+y*web.Canvas.Height/720)
}

func channelInput() string {
	os.Remove(shot + ".channel-input.json")
	request("computer-input")
	data, err := os.ReadFile(shot + ".channel-input.json")
	for attempt := 0; err != nil && attempt < 40; attempt++ {
		time.Sleep(50 * time.Millisecond)
		data, err = os.ReadFile(shot + ".channel-input.json")
	}
	require(err == nil, "read synthetic channel input")
	var value struct {
		Text string `json:"text"`
	}
	require(json.Unmarshal(data, &value) == nil, "decode channel input")
	return value.Text
}

func main() {
	flag.StringVar(&shot, "shot", "", "Background Desktop screenshot path")
	flag.StringVar(&browser, "browser", "", "Synthetic browser session ID")
	flag.StringVar(&project, "project", "", "Synthetic project ID")
	flag.StringVar(&output, "output", "", "Evidence directory")
	phase := flag.String("phase", "focus", "focus, scroll, channel, unfocused, compositing, latency, or cursor")
	cursorText := flag.String("cursor-text", "300,260", "Remote text field coordinates")
	cursorLink := flag.String("cursor-link", "140,326", "Remote link coordinates")
	latencyCount := flag.Int("latency-count", 24, "Alternating quality samples")
	matrixLanguage := flag.String("matrix-language", "", "Run only this compositing language")
	matrixTheme := flag.String("matrix-theme", "", "Run only this compositing theme")
	message := flag.String("message", "", "Jump to an existing browser message")
	hover := flag.String("hover", "", "Thread card hover position x,y")
	flag.Parse()
	require(shot != "" && browser != "" && project != "" && output != "", "all paths and IDs required")
	require(*latencyCount > 0 && *latencyCount%2 == 0, "latency sample count must be positive and even")
	require(*matrixLanguage == "" || *matrixLanguage == "en-US" || *matrixLanguage == "zh-CN", "invalid matrix language")
	require(*matrixTheme == "" || *matrixTheme == "dark" || *matrixTheme == "light", "invalid matrix theme")
	require(os.MkdirAll(output, 0700) == nil, "create output")
	request("main:" + project)
	time.Sleep(time.Second)
	if *message != "" {
		request("main-jump:" + *message)
		time.Sleep(2 * time.Second)
	}
	inline, web := action("inline", "inspect")
	require(web.Input.ViewOnly && !web.Input.Interactive, "inline captures input")
	if *phase == "cursor" {
		action("expand", "expand")
		time.Sleep(time.Second)
		_, web = action("expanded", "inspect")
		cursors := map[string]string{}
		for _, point := range []struct{ label, position string }{{"text", *cursorText}, {"link", *cursorLink}} {
			var remoteX, remoteY float64
			_, err := fmt.Sscanf(point.position, "%f,%f", &remoteX, &remoteY)
			require(err == nil, "invalid cursor coordinate")
			probe(point.label+"-move", map[string]any{"action": "move", "x": web.Canvas.X + remoteX*web.Canvas.Width/1280, "y": web.Canvas.Y + remoteY*web.Canvas.Height/720})
			time.Sleep(2 * time.Second)
			_, current := action(point.label, "inspect")
			cursors[point.label] = current.Input.Cursor
			_, encoded, found := strings.Cut(current.Input.Cursor, "base64,")
			require(found, "remote cursor image missing")
			encoded, _, _ = strings.Cut(encoded, "\"")
			image, err := base64.StdEncoding.DecodeString(encoded)
			require(err == nil, "invalid remote cursor image")
			require(os.WriteFile(filepath.Join(output, point.label+"-cursor.png"), image, 0600) == nil, "save remote cursor")
		}
		require(cursors["text"] != cursors["link"], "remote cursor did not change")
		action("escape", "escape")
		fmt.Println("CURSOR_PASS")
		return
	}
	if *phase == "latency" {
		action("expand", "expand")
		time.Sleep(time.Second)
		_, web = action("expanded", "inspect")
		remote("input", web, 300, 280)
		action("armed", "latency-arm")
		samples := []map[string]any{}
		for index := 0; index < *latencyCount; index++ {
			quality := 6
			if index%2 == 1 {
				quality = 2
			}
			probe(fmt.Sprintf("quality-%02d", index), map[string]any{"action": "quality", "quality": quality})
			time.Sleep(400 * time.Millisecond)
			probe(fmt.Sprintf("key-%02d", index), map[string]any{"action": "type", "text": "x"})
			deadline := time.Now().Add(12 * time.Second)
			for time.Now().Before(deadline) {
				time.Sleep(200 * time.Millisecond)
				_, web = action(fmt.Sprintf("echo-%02d", index), "inspect")
				if len(web.Latency.Samples) > index {
					break
				}
			}
			require(len(web.Latency.Samples) == index+1 && web.Latency.TimedOut == 0, "remote marker did not echo key")
			samples = append(samples, map[string]any{"quality": quality, "ms": web.Latency.Samples[index]})
			data, _ := json.MarshalIndent(samples, "", "  ")
			require(os.WriteFile(filepath.Join(output, "latency.json"), data, 0600) == nil, "save latency sample")
		}
		data, _ := json.MarshalIndent(samples, "", "  ")
		fmt.Println("LATENCY_PASS", string(data))
		action("escape", "escape")
		return
	}
	if *phase == "compositing" {
		require(*hover != "", "hover coordinate required")
		request("side-tab:sessions")
		for _, language := range []string{"en-US", "zh-CN"} {
			if *matrixLanguage != "" && *matrixLanguage != language {
				continue
			}
			request("language:" + language)
			for _, theme := range []string{"dark", "light"} {
				if *matrixTheme != "" && *matrixTheme != theme {
					continue
				}
				label := language + "-" + theme
				request("theme:" + theme)
				request("hover:10,10")
				time.Sleep(time.Second)
				before, _ := action(label+"-inline", "inspect")
				request("hover:" + *hover)
				time.Sleep(time.Second)
				hovered, live := action(label+"-hover", "inspect")
				require(!hovered.Hidden && hovered.MaskActive && live.Connected, "hover removed live preview or did not show summary")
				require(hovered.Parent == before.Parent, "hover replaced browser")
				request("hover:10,10")
				time.Sleep(300 * time.Millisecond)
				action(label+"-expand", "expand")
				time.Sleep(500 * time.Millisecond)
				full, live := action(label+"-fullscreen", "inspect")
				require(full.LayerZ > 1 && !full.MaskActive && live.Input.Interactive, "fullscreen remains below native animations or masked")
				require(live.Background != "rgba(0, 0, 0, 0)" && live.Close != "", "fullscreen chrome is transparent or unlabelled")
				action(label+"-escape", "escape")
				time.Sleep(500 * time.Millisecond)
				closed, live := action(label+"-closed", "inspect")
				require(closed.LayerZ == 0 && live.Input.ViewOnly && closed.Parent == before.Parent, "exit changed browser lifetime or stacking")
			}
		}
		fmt.Println("COMPOSITING_PASS")
		return
	}
	initialInput := channelInput()
	if *phase == "unfocused" {
		click("open-unfocused", inline.Bounds[2]/2, inline.Bounds[3]/2)
		probe("type-unfocused", map[string]any{"action": "type", "text": "loadingkeys"})
		require(channelInput() == initialInput, "unfocused desktop keys leaked into channel")
		action("escape-unfocused", "escape")
		fmt.Println("UNFOCUSED_PASS")
		return
	}
	if *phase == "channel" {
		native, _ := action("composer-responder", "inspect")
		require(strings.Contains(native.Responder, "GPUIView"), "composer did not receive focus")
		request("computer-input:focus")
		probe("composer-typed", map[string]any{"action": "type", "text": "browser focus restored"})
		require(channelInput() == initialInput+"browser focus restored", "channel did not receive typed text")
		fmt.Println("CHANNEL_INPUT_PASS: native text read back after local input focus; not submitted")
		return
	}
	if *phase == "scroll" {
		request("scroll-up:1800")
		time.Sleep(time.Second)
		offscreen, _ := action("offscreen", "inspect")
		require(offscreen.Hidden || offscreen.Container[3] == 0, "offscreen native surface is visible")
		request("main:" + project)
		time.Sleep(time.Second)
		restored, web := action("returned", "inspect")
		require(!restored.Hidden && restored.Container[3] > 0 && web.Connected, "preview did not return")
		require(web.Input.ViewOnly, "restored preview accepts input")
		fmt.Println("SCROLL_PASS")
		return
	}
	click("open", inline.Bounds[2]/2, inline.Bounds[3]/2)
	time.Sleep(400 * time.Millisecond)
	opened, web := action("opened", "inspect")
	require(opened.Parent == inline.Parent, "opening reparents the live WebView")
	require(web.Input.Interactive && !web.Input.ViewOnly, "fullscreen input disabled")
	remote("click-check", web, 400, 196)
	remote("username", web, 640, 326)
	probe("type", map[string]any{"action": "type", "text": "demo"})
	remote("code", web, 640, 416)
	probe("paste", map[string]any{"action": "paste", "text": "desktop-paste-ok"})
	action("leave", "mouseleave")
	time.Sleep(250 * time.Millisecond)
	native, web := action("after-leave", "inspect")
	require(web.Input.ViewOnly && !web.Input.Captured, "mouseleave did not release input")
	require(strings.Contains(native.Responder, "FennecComputerWebView"), "mouseleave sent keyboard to an inert window container")
	remote("reenter", web, 640, 326)
	probe("reenter-type", map[string]any{"action": "type", "text": "x"})
	action("backspace", "backspace")
	require(channelInput() == initialInput, "remote typing leaked into channel")
	action("escape", "escape")
	time.Sleep(400 * time.Millisecond)
	native, web = action("after-escape", "inspect")
	require(!web.Input.Interactive && web.Input.ViewOnly, "Escape did not restore preview")
	require(strings.Contains(native.Responder, "GPUIView"), "Escape did not restore channel keyboard responder")
	require(native.Parent == inline.Parent, "closing reparents the live WebView")
	click("reopen", native.Bounds[2]/2, native.Bounds[3]/2)
	time.Sleep(300 * time.Millisecond)
	native, web = action("reopened", "inspect")
	remote("submit", web, 384, 536)
	action("frame-start", "frame-start")
	click("close-button", native.Bounds[2]-18, 18)
	time.Sleep(400 * time.Millisecond)
	native, web = action("after-button", "inspect")
	require(!web.Input.Interactive && strings.Contains(native.Responder, "GPUIView"), "close button did not release focus")
	fmt.Println("FOCUS_PASS")
}
