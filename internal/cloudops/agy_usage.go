package cloudops

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fennec/internal/setup"
	"fennec/internal/subscriptions"
)

var agyCache struct {
	sync.Mutex
	home     string
	identity [32]byte
	expires  time.Time
	windows  []subscriptions.UsageWindow
}

func agyUsage(ctx context.Context, home string) []subscriptions.UsageWindow {
	agyCache.Lock()
	defer agyCache.Unlock()
	identity, ok := setup.AgyUsageIdentity(home)
	if !ok || ctx.Err() != nil {
		return nil
	}
	if agyCache.home == home && agyCache.identity == identity && time.Now().Before(agyCache.expires) {
		return agyCache.windows
	}
	probe, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, filepath.Join(home, ".local/fennec/agents/bin/agy"), "usage", "--json")
	cmd.Dir = home
	cmd.Env = setup.SystemCertificateEnvironment([]string{"HOME=" + home, "PATH=/usr/local/bin:/usr/bin:/bin", "DBUS_SESSION_BUS_ADDRESS=disabled:"})
	data, err := cmd.Output()
	if current, ok := setup.AgyUsageIdentity(home); !ok || current != identity || ctx.Err() != nil {
		return nil
	}
	agyCache.home, agyCache.identity = home, identity
	agyCache.windows = nil
	agyCache.expires = time.Now().Add(30 * time.Second)
	if err == nil {
		agyCache.windows = agyWindows(data)
		if len(agyCache.windows) > 0 {
			agyCache.expires = time.Now().Add(2 * time.Minute)
		}
	}
	return agyCache.windows
}

func agyWindows(data []byte) []subscriptions.UsageWindow {
	var summary struct {
		Groups []struct {
			Name    string `json:"name"`
			Buckets []struct {
				Name              string   `json:"name"`
				Window            string   `json:"window"`
				Disabled          bool     `json:"disabled"`
				RemainingFraction *float64 `json:"remaining_fraction"`
				ResetTime         string   `json:"reset_time"`
			} `json:"buckets"`
		} `json:"groups"`
	}
	if json.Unmarshal(data, &summary) != nil {
		return nil
	}
	var windows []subscriptions.UsageWindow
	for _, group := range summary.Groups {
		for _, bucket := range group.Buckets {
			fraction := bucket.RemainingFraction
			if bucket.Disabled || fraction == nil || *fraction < 0 || *fraction > 1 {
				continue
			}
			name := strings.TrimSpace(bucket.Name)
			if name == "" {
				name = group.Name
			}
			if bucket.Window != "" && bucket.Window != name {
				name = strings.TrimSpace(name + " " + bucket.Window)
			}
			reset, _ := time.Parse(time.RFC3339, bucket.ResetTime)
			left := *fraction * 100
			windows = append(windows, subscriptions.UsageWindow{Name: name, Left: left, Used: 100 - left, ResetsAt: reset.UTC()})
		}
	}
	return windows
}
