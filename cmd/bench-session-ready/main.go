package main

import (
	"context"
	"encoding/json"
	"fennec/internal/control"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func main() {
	restart := flag.Bool("restart", false, "Restart only the daemon before each sample")
	samples := flag.Int("samples", 3, "Number of samples")
	limit := flag.Duration("limit", 5*time.Second, "Maximum time to a confirmed session list")
	binary := flag.String("binary", "/Applications/Fennec.app/Contents/MacOS/fen", "Installed CLI")
	flag.Parse()
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}
	client := control.Client{Socket: filepath.Join(home, ".config/fennec/ipc/control.sock")}
	failed := false
	for sample := 0; sample < *samples; sample++ {
		started := time.Now()
		if *restart {
			if output, err := exec.Command(*binary, "daemon", "stop").CombinedOutput(); err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", output, err)
				os.Exit(1)
			}
			started = time.Now()
			if output, err := exec.Command(*binary, "daemon", "start").CombinedOutput(); err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", output, err)
				os.Exit(1)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		var listing struct {
			Loaded    bool              `json:"loaded"`
			Terminals []json.RawMessage `json:"terminals"`
		}
		var lastErr error
		for {
			lastErr = client.Call(ctx, "sessions.list", nil, &listing)
			if lastErr == nil && listing.Loaded {
				break
			}
			select {
			case <-ctx.Done():
				lastErr = ctx.Err()
			case <-time.After(100 * time.Millisecond):
				continue
			}
			break
		}
		cancel()
		elapsed := time.Since(started)
		result := map[string]any{"sample": sample + 1, "restart": *restart, "started": started.Format(time.RFC3339Nano), "elapsed_ms": float64(elapsed.Microseconds()) / 1000, "sessions": len(listing.Terminals), "loaded": listing.Loaded, "limit_ms": limit.Milliseconds()}
		if lastErr != nil {
			result["error"] = lastErr.Error()
		}
		json.NewEncoder(os.Stdout).Encode(result)
		failed = failed || lastErr != nil || !listing.Loaded || elapsed > *limit
	}
	if failed {
		os.Exit(1)
	}
}
