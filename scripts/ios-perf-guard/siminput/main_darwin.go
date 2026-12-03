package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type rectangle struct{ X, Y, Width, Height float64 }

func (rect rectangle) pixels() image.Rectangle {
	return image.Rect(int(math.Ceil(rect.X)), int(math.Ceil(rect.Y)), int(math.Floor(rect.X+rect.Width)), int(math.Floor(rect.Y+rect.Height)))
}

func main() {
	device := flag.String("device", "", "dedicated simulator UDID")
	developer := flag.String("developer", "/Applications/Xcode.app/Contents/Developer", "Xcode developer directory")
	directory := flag.String("dir", "/tmp/fennec-ios-perf", "private benchmark directory")
	count := flag.Int("count", 50, "measured input/send pairs after calibration")
	source := flag.String("source", "development", "source commit")
	flag.Parse()
	if err := run(*developer, *device, *directory, *source, *count); err != nil {
		log.Fatal(err)
	}
}

type frames struct {
	Composer, Message   rectangle
	Scale               float64
	LivePendingVerified bool `json:"live_pending_verified"`
}

func readFrames(path string, timeout time.Duration) (frames, error) {
	var result frames
	deadline := time.Now().Add(timeout)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			return result, json.Unmarshal(data, &result)
		}
		if time.Now().After(deadline) {
			return result, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func regions(ready frames) (image.Rectangle, image.Rectangle, error) {
	inputRegion := ready.Composer.pixels()
	inputRegion.Max.X = inputRegion.Min.X + int(10*ready.Scale)
	messageRegion := image.Rect(ready.Message.pixels().Max.X-int(130*ready.Scale), inputRegion.Min.Y-int(200*ready.Scale), ready.Message.pixels().Max.X, inputRegion.Min.Y)
	if inputRegion.Empty() || messageRegion.Empty() || inputRegion.Min.Y < 0 || messageRegion.Min.Y < 0 {
		return inputRegion, messageRegion, fmt.Errorf("invalid regions: %+v", ready)
	}
	return inputRegion, messageRegion, nil
}

func run(developer, device, directory, source string, count int) error {
	if count < 20 || count > 64 {
		return fmt.Errorf("20 to 64 samples required")
	}
	ready, err := readFrames(filepath.Join(directory, "input-ready.json"), 90*time.Second)
	if err != nil {
		return fmt.Errorf("XCTest did not prepare input regions: %w", err)
	}
	if !ready.LivePendingVerified {
		return fmt.Errorf("XCTest did not verify the live pending-message path")
	}
	if err := openSimulator(developer, device); err != nil {
		return err
	}
	time.Sleep(250 * time.Millisecond)
	inputTargets := make([]*image.RGBA, 2)
	for index, usage := range []uint32{16, 26} {
		for repeat := 0; repeat < 4; repeat++ {
			key(usage)
			time.Sleep(30 * time.Millisecond)
		}
		key(40)
		time.Sleep(350 * time.Millisecond)
		pending, err := captureRegion(image.Rectangle{})
		if err != nil {
			return err
		}
		if err := savePNG(filepath.Join(directory, fmt.Sprintf("input-pending-%d.png", index)), pending); err != nil {
			return err
		}
		time.Sleep(1050 * time.Millisecond)
	}
	// The warm-up keys can show or hide the system keyboard and move the
	// composer (FEN-835), so take the regions from frames XCTest reads now.
	if err := os.WriteFile(filepath.Join(directory, "input-reframe"), nil, 0600); err != nil {
		return err
	}
	ready, err = readFrames(filepath.Join(directory, "input-reframed.json"), 30*time.Second)
	if err != nil {
		return fmt.Errorf("XCTest did not report frames after warm-up: %w", err)
	}
	inputRegion, messageRegion, err := regions(ready)
	if err != nil {
		return err
	}
	for index, usage := range []uint32{16, 26} {
		key(usage)
		time.Sleep(200 * time.Millisecond)
		frame, err := captureRegion(inputRegion)
		if err != nil {
			return err
		}
		inputTargets[index] = frame
		for repeat := 0; repeat < 3; repeat++ {
			key(usage)
			time.Sleep(20 * time.Millisecond)
		}
		key(40)
		time.Sleep(1400 * time.Millisecond)
	}
	inputMask, err := differenceMask(inputTargets[0], inputTargets[1])
	if err != nil {
		return fmt.Errorf("input calibration: %w", err)
	}
	for index := range inputTargets {
		if err := savePNG(filepath.Join(directory, fmt.Sprintf("input-template-%d.png", index)), inputTargets[index]); err != nil {
			return err
		}
	}
	metrics := map[string]any{}
	var inputValues, sendValues []float64
	var fixture map[string]any
	fixtureData, err := os.ReadFile(filepath.Join(directory, "input-fixture.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(fixtureData, &fixture); err != nil {
		return err
	}
	if rendered, _ := fixture["rendered_messages"].(float64); rendered < 20 {
		return fmt.Errorf("real-scale fixture requires at least 20 rendered messages")
	}
	samples, err := os.OpenFile(filepath.Join(directory, "input-samples.jsonl"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer samples.Close()
	encoder := json.NewEncoder(samples)
	for sample := 0; sample < count; sample++ {
		index := sample % 2
		usage := []uint32{16, 26}[index]
		elapsed, err := measure(usage, inputRegion, inputTargets[index], inputMask)
		if err != nil {
			return fmt.Errorf("input sample %d: %w", sample, err)
		}
		inputValues = append(inputValues, elapsed)
		text := ""
		for bit := 0; bit < 6; bit++ {
			letter := []string{"m", "w"}[(sample>>bit)&1]
			text += letter
			if bit == 0 {
				continue
			}
			key([]uint32{16, 26}[(sample>>bit)&1])
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		elapsed, err = measureSend(sample, text, messageRegion, directory)
		if err != nil {
			return fmt.Errorf("send sample %d: %w", sample, err)
		}
		sendValues = append(sendValues, elapsed)
		if err := encoder.Encode(map[string]any{"sample": sample + 1, "at": time.Now().UTC().Format(time.RFC3339Nano), "input_ms": inputValues[sample], "send_ms": elapsed}); err != nil {
			return err
		}
		log.Printf("sample %d input=%.2fms send=%.2fms", sample+1, inputValues[sample], elapsed)
	}
	metrics["ios.keyboard_to_pixel_ms"] = map[string]any{"values": inputValues}
	metrics["ios.return_to_pixel_ms"] = map[string]any{"values": sendValues}
	report := map[string]any{"kind": "ios_input", "at": time.Now().UTC().Format(time.RFC3339Nano), "metrics": metrics,
		"provenance": map[string]any{"device": device, "measurement_boundary": "host monotonic clock immediately before DTUHID system key-down/up enqueue to first compositor-present notification whose IOSurface contains the verified new glyph; send frames are timestamped live and matched retrospectively against each unique message verified by XCTest; includes polling/readback and actual animation; no XCTest idle wait or acknowledgement gate; excludes physical display scanout", "samples": count, "input_region": inputRegion, "message_region": messageRegion, "input_mask_pixels": len(inputMask), "regions_from": "XCTest frames re-read after warm-up keys", "transport": "fixture; measured acknowledgements delayed 1000ms", "client_network": "local Simulator; client location/ISP unknown; no network in timed path", "server": "in-process fixture, provider/region/zone not applicable"}}
	provenance := report["provenance"].(map[string]any)
	provenance["source"] = source
	provenance["fixture"] = fixture
	provenance["host"], _ = os.Hostname()
	devicesData, err := exec.Command("xcrun", "simctl", "list", "devices", "--json").Output()
	if err != nil {
		return err
	}
	var devices struct {
		Devices map[string][]struct{ UDID, Name string }
	}
	if err := json.Unmarshal(devicesData, &devices); err != nil {
		return err
	}
	for runtime, candidates := range devices.Devices {
		for _, candidate := range candidates {
			if candidate.UDID == device {
				provenance["runtime"], provenance["device_name"] = runtime, candidate.Name
			}
		}
	}
	for name, command := range map[string][]string{"os": {"sw_vers"}, "xcode": {"xcodebuild", "-version"}, "hardware": {"sysctl", "hw.model", "hw.ncpu", "hw.memsize"}, "load": {"uptime"}} {
		output, err := exec.Command(command[0], command[1:]...).CombinedOutput()
		if err != nil {
			return err
		}
		provenance[name] = string(output)
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, "input-bench.json"), data, 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "input-done"), nil, 0600)
}

func measure(usage uint32, region image.Rectangle, target *image.RGBA, mask []int) (float64, error) {
	before, err := captureRegion(region)
	if err != nil {
		return 0, err
	}
	if matches(before, target, mask) {
		return 0, fmt.Errorf("target already present before injection")
	}
	previousFrame := presentations()
	start := time.Now()
	key(usage)
	for time.Since(start) < 3*time.Second {
		currentFrame := presentations()
		if currentFrame == previousFrame {
			time.Sleep(time.Millisecond)
			continue
		}
		previousFrame = currentFrame
		frame, err := captureRegion(region)
		if err != nil {
			return 0, err
		}
		if matches(frame, target, mask) {
			return float64(time.Since(start).Nanoseconds()) / 1e6, nil
		}
		time.Sleep(time.Millisecond)
	}
	frame, _ := captureRegion(image.Rectangle{})
	if frame != nil {
		_ = savePNG("/tmp/fennec-ios-perf/input-failure.png", frame)
	}
	return 0, fmt.Errorf("glyph not presented within 3s")
}

func measureSend(sample int, text string, region image.Rectangle, directory string) (float64, error) {
	before, err := captureRegion(region)
	if err != nil {
		return 0, err
	}
	type observedFrame struct {
		pixels  *image.RGBA
		elapsed float64
	}
	var frames []observedFrame
	previous := presentations()
	start := time.Now()
	key(40)
	for time.Since(start) < 1500*time.Millisecond {
		current := presentations()
		if current != previous {
			previous = current
			frame, err := captureRegion(region)
			if err != nil {
				return 0, err
			}
			frames = append(frames, observedFrame{frame, float64(time.Since(start).Nanoseconds()) / 1e6})
		}
		time.Sleep(time.Millisecond)
	}
	request, _ := json.Marshal(map[string]any{"sample": sample, "text": text})
	requestPath := filepath.Join(directory, "input-verify.json")
	if err := os.WriteFile(requestPath+".tmp", request, 0600); err != nil {
		return 0, err
	}
	if err := os.Rename(requestPath+".tmp", requestPath); err != nil {
		return 0, err
	}
	var verified struct {
		Sample int
		Frame  rectangle
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(directory, "input-verified.json"))
		if err == nil && json.Unmarshal(data, &verified) == nil && verified.Sample == sample {
			break
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("XCTest did not verify unique message %d", sample)
		}
		time.Sleep(50 * time.Millisecond)
	}
	textRect := verified.Frame.pixels()
	if !textRect.In(region) {
		return 0, fmt.Errorf("verified message outside capture strip: %v not in %v", textRect, region)
	}
	target, err := captureRegion(image.Rect(region.Min.X, textRect.Min.Y, region.Max.X, textRect.Max.Y))
	if err != nil {
		return 0, err
	}
	mask, err := outlinedGlyphMask(target)
	if err != nil {
		return 0, err
	}
	if matches(before, target, mask) {
		return 0, fmt.Errorf("unique message already present before Return")
	}
	if err := savePNG(filepath.Join(directory, fmt.Sprintf("message-template-%02d.png", sample)), target); err != nil {
		return 0, err
	}
	for _, frame := range frames {
		if matches(frame.pixels, target, mask) {
			if sample == 0 {
				_ = savePNG(filepath.Join(directory, "input-first-send.png"), frame.pixels)
			}
			return frame.elapsed, nil
		}
	}
	return 0, fmt.Errorf("verified glyph absent from all %d compositor frames within 1500ms", len(frames))
}

func savePNG(path string, frame image.Image) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return png.Encode(file, frame)
}
