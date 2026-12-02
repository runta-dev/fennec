package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"math"
	"net"
	"os"
	"os/exec"
	"sort"
	"time"
)

func pixelDistance(first, second []byte) int {
	distance := 0
	for channel := 0; channel < 3; channel++ {
		delta := int(first[channel]) - int(second[channel])
		if delta < 0 {
			delta = -delta
		}
		distance = max(distance, delta)
	}
	return distance
}

func glyphMask(blank, blankLater, typed, typedLater *image.RGBA) ([]int, error) {
	if blank.Rect != blankLater.Rect || blank.Rect != typed.Rect || blank.Rect != typedLater.Rect {
		return nil, fmt.Errorf("calibration dimensions changed")
	}
	var mask []int
	columns := map[int]bool{}
	rows := map[int]bool{}
	for offset := 0; offset < len(blank.Pix); offset += 4 {
		if pixelDistance(blank.Pix[offset:], typed.Pix[offset:]) >= 40 &&
			pixelDistance(blank.Pix[offset:], blankLater.Pix[offset:]) <= 3 &&
			pixelDistance(typed.Pix[offset:], typedLater.Pix[offset:]) <= 3 {
			mask = append(mask, offset)
			columns[(offset%blank.Stride)/4] = true
			rows[offset/blank.Stride] = true
		}
	}
	if len(mask) < 16 || len(columns) < 5 || len(rows) < 5 || len(columns) > 40 || len(rows) > 40 {
		return nil, fmt.Errorf("calibration did not isolate a glyph: %d pixels, %d columns, %d rows", len(mask), len(columns), len(rows))
	}
	return mask, nil
}

func glyphMatches(frame, target *image.RGBA, mask []int) bool {
	if frame.Rect != target.Rect || len(mask) == 0 {
		return false
	}
	matched := 0
	for _, offset := range mask {
		if pixelDistance(frame.Pix[offset:], target.Pix[offset:]) <= 8 {
			matched++
		}
	}
	return matched*100 >= len(mask)*98
}

func inputBench(args []string) error {
	flags := flag.NewFlagSet("input", flag.ExitOnError)
	address := flags.String("vnc", "", "loopback VNC address of the exclusively leased Tart VM")
	regionPath := flags.String("region", "", "Desktop input-region JSON copied from the VM")
	out := flags.String("out", "", "report path")
	source := flags.String("source", "", "source commit")
	count := flags.Int("count", 50, "measured key presses after calibration")
	guestInfo := flags.String("guest-info", "", "guest OS and VM specification provenance file")
	flags.Parse(args)
	host, _, err := net.SplitHostPort(*address)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() || *out == "" || *count < 20 {
		return fmt.Errorf("loopback -vnc, -out and count >=20 required; use an exclusively leased VM")
	}
	password := os.Getenv("PERF_GUARD_VNC_PASSWORD")
	if password == "" {
		return fmt.Errorf("PERF_GUARD_VNC_PASSWORD is required")
	}
	var region struct{ X, Y, Width, Height, Scale float64 }
	raw, err := os.ReadFile(*regionPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &region); err != nil {
		return err
	}
	if region.Scale != 1 {
		return fmt.Errorf("measurement requires VM display scale 1, got %g", region.Scale)
	}
	bounds := image.Rect(int(math.Floor(region.X)), int(math.Floor(region.Y)), int(math.Ceil(region.X+region.Width)), int(math.Ceil(region.Y+region.Height)))
	client, err := connectFramebuffer(*address, password)
	if err != nil {
		return err
	}
	defer client.Close()
	localHost, _ := os.Hostname()
	commandOutput := func(name string, arguments ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, name, arguments...).CombinedOutput()
		if err != nil {
			return fmt.Sprintf("unknown: %v", err)
		}
		return string(output)
	}
	guest, _ := os.ReadFile(*guestInfo)
	report := map[string]any{
		"kind": "system_input", "source": *source, "host": localHost,
		"at": time.Now().UTC().Format(time.RFC3339), "requested_samples": *count,
		"host_os": commandOutput("/usr/bin/sw_vers"), "host_load": commandOutput("/usr/bin/uptime"),
		"host_hardware": commandOutput("/usr/sbin/sysctl", "hw.model", "hw.ncpu", "hw.memsize"),
		"tart_version":  commandOutput("/opt/homebrew/bin/tart", "--version"), "guest": string(guest),
		"boundary":    "Jarvis monotonic clock before RFB key-down write to first received Tart compositor framebuffer matching the typed glyph; includes virtual HID, guest input/render/composition and loopback capture/transport; excludes physical keyboard electronics and display scanout/photons",
		"environment": map[string]any{"client_location": "unknown (Jarvis worker)", "client_network": "host loopback; no WAN", "server": "local Tart macOS VM on Jarvis; no cloud server", "cloud_provider_region_zone": "not applicable", "display_scale": region.Scale, "capture_region": bounds, "workload": "focused Desktop main composer, seed i, physical virtual-HID m then BackSpace, account preview fixture"},
	}
	var values, captures []float64
	runErr := func() error {
		capture := func() (*image.RGBA, error) {
			start := time.Now()
			reader, err := connectFramebuffer(*address, password)
			if err != nil {
				return nil, err
			}
			frame, err := reader.capture(bounds)
			reader.Close()
			captures = append(captures, float64(time.Since(start))/float64(time.Millisecond))
			return frame, err
		}
		blank, err := capture()
		if err != nil {
			return err
		}
		time.Sleep(600 * time.Millisecond)
		blankLater, err := capture()
		if err != nil {
			return err
		}
		if err := client.key('m'); err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		typed, err := capture()
		if err != nil {
			return err
		}
		time.Sleep(600 * time.Millisecond)
		typedLater, err := capture()
		if err != nil {
			return err
		}
		for suffix, frame := range map[string]*image.RGBA{"before": blank, "after": typed} {
			file, err := os.OpenFile(*out+"."+suffix+".png", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			encodeErr := png.Encode(file, frame)
			closeErr := file.Close()
			if encodeErr != nil {
				return encodeErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
		mask, err := glyphMask(blank, blankLater, typed, typedLater)
		if err != nil {
			return err
		}
		report["glyph_pixels"] = len(mask)
		await := func(target *image.RGBA) error {
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				frame, err := capture()
				if err != nil {
					return err
				}
				if glyphMatches(frame, target, mask) {
					return nil
				}
			}
			return fmt.Errorf("glyph not observed within 2 seconds")
		}
		for index := 0; index < *count; index++ {
			if err := client.key(0xff08); err != nil {
				return err
			}
			if err := await(blank); err != nil {
				return fmt.Errorf("reset sample %d: %w", index, err)
			}
			time.Sleep(time.Duration(37+index%17) * time.Millisecond)
			start := time.Now()
			if err := client.key('m'); err != nil {
				return err
			}
			if err := await(typed); err != nil {
				return fmt.Errorf("input sample %d: %w", index, err)
			}
			values = append(values, float64(time.Since(start))/float64(time.Millisecond))
		}
		return nil
	}()
	report["values_ms"] = values
	report["capture_round_trip_ms"] = captures
	if runErr != nil {
		report["failure"] = runErr.Error()
	} else {
		report["metrics"] = map[string]any{"desktop.system_input_to_pixels_ms": map[string]any{"values": values}}
		sorted := append([]float64(nil), values...)
		sort.Float64s(sorted)
		report["summary"] = map[string]any{"p50_ms": median(sorted), "p95_ms": percentile(sorted, .95), "worst_ms": sorted[len(sorted)-1], "count": len(sorted)}
		fmt.Printf("system input: n=%d p50=%.2f p95=%.2f worst=%.2f ms\n", len(sorted), median(sorted), percentile(sorted, .95), sorted[len(sorted)-1])
	}
	raw, err = json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, append(raw, '\n'), 0600); err != nil {
		return err
	}
	return runErr
}
