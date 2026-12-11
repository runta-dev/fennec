package placement

import (
	"context"
	"errors"
	"fennec/internal/tailnet"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func mac(cpu, load float64, usedGiB uint64) *tailnet.Metrics {
	return &tailnet.Metrics{Name: "Mac mini", OSName: "macOS", CPUCount: 14, CPUPercent: cpu, Load1: load, MemTotal: 64 * gib, MemUsed: usedGiB * gib, DiskTotal: 500 * gib, DiskUsed: 200 * gib}
}

func linux(cpu, load float64, usedGiB uint64) *tailnet.Metrics {
	return &tailnet.Metrics{Name: "build-box", OSName: "Ubuntu", CPUCount: 16, CPUPercent: cpu, Load1: load, MemTotal: 32 * gib, MemUsed: usedGiB * gib, DiskTotal: 500 * gib, DiskUsed: 100 * gib}
}

func cloudAt(usedGiB uint64, cpu float64) *tailnet.Metrics {
	return &tailnet.Metrics{Name: "cloud", OSName: "Ubuntu", CPUCount: 8, CPUPercent: cpu, Load1: 2, MemTotal: 16 * gib, MemUsed: usedGiB * gib}
}

func TestDecide(t *testing.T) {
	idleMac := Worker{Alias: "mini", Metrics: mac(10, 2, 20)}
	busyMac := Worker{Alias: "mini", Metrics: mac(90, 13, 20)}
	idleLinux := Worker{Alias: "box", Metrics: linux(5, 1, 8)}
	offline := Worker{Alias: "laptop"}
	for _, test := range []struct {
		name     string
		cloud    *tailnet.Metrics
		workers  []Worker
		need     Need
		dest     string
		reason   string
		firstTry string
	}{
		{"cloud with room keeps it", cloudAt(6, 20), []Worker{idleMac}, Need{Platform: PlatformAny}, Cloud, ReasonCloudHasRoom, ""},
		{"low cloud memory offloads", cloudAt(13, 20), []Worker{idleMac}, Need{Platform: PlatformAny}, "mini", ReasonCloudBusy, "mini"},
		{"high cloud CPU offloads", cloudAt(6, 95), []Worker{idleMac}, Need{Platform: PlatformAny}, "mini", ReasonCloudBusy, "mini"},
		{"most room first", cloudAt(13, 20), []Worker{idleMac, idleLinux}, Need{Platform: PlatformAny}, "box", ReasonCloudBusy, "box"},
		{"preferred worker wins a near tie", cloudAt(13, 20), []Worker{idleMac, idleLinux}, Need{Platform: PlatformAny, Prefer: "mini"}, "mini", ReasonCloudBusy, "mini"},
		{"Linux-only skips macOS", cloudAt(13, 20), []Worker{idleMac, idleLinux}, Need{Platform: PlatformLinux}, "box", ReasonCloudBusy, "box"},
		{"busy workers defer", cloudAt(13, 20), []Worker{busyMac, offline}, Need{Platform: PlatformAny}, Deferred, ReasonWorkersBusy, ""},
		{"offline workers fall back to cloud", cloudAt(13, 20), []Worker{offline}, Need{Platform: PlatformAny}, Cloud, ReasonNoWorker, ""},
		{"no workers fall back to cloud", cloudAt(13, 20), nil, Need{Platform: PlatformAny}, Cloud, ReasonNoWorker, ""},
		{"unknown cloud tries workers", nil, []Worker{idleMac}, Need{Platform: PlatformAny}, "mini", ReasonCloudUnknown, "mini"},
		{"macOS step leaves an idle cloud", cloudAt(4, 5), []Worker{idleMac, idleLinux}, Need{Platform: PlatformMacOS}, "mini", ReasonPlatform, "mini"},
		{"macOS step waits for a busy Mac", cloudAt(4, 5), []Worker{busyMac}, Need{Platform: PlatformMacOS}, Deferred, ReasonWorkersBusy, ""},
		{"macOS step without a Mac", cloudAt(4, 5), []Worker{idleLinux}, Need{Platform: PlatformMacOS}, Unavailable, ReasonNoPlatform, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan := Decide(test.cloud, PlatformLinux, test.workers, test.need)
			if plan.Destination != test.dest || plan.Reason != test.reason {
				t.Fatalf("got %s/%s, want %s/%s", plan.Destination, plan.Reason, test.dest, test.reason)
			}
			if test.firstTry != "" && (len(plan.Order) == 0 || plan.Order[0].Alias != test.firstTry) {
				t.Fatalf("order %+v", plan.Order)
			}
			for _, w := range plan.Order {
				if test.firstTry != "" && w.State != "ready" {
					t.Fatalf("a worker without room is in the try order: %+v", w)
				}
			}
		})
	}
}

func TestWorkerRoom(t *testing.T) {
	w := Worker{Alias: "mini", Metrics: mac(10, 2, 20)}
	if !HasRoom(w) || Slots(w.Metrics) != 2 {
		t.Fatalf("idle 14-core 64 GiB Mac: room=%v slots=%d", HasRoom(w), Slots(w.Metrics))
	}
	w.Active = 2
	if HasRoom(w) {
		t.Fatal("a worker with every slot taken has room")
	}
	full := Worker{Alias: "mini", Metrics: mac(10, 2, 20)}
	full.Metrics.DiskUsed = full.Metrics.DiskTotal - 5*gib
	if HasRoom(full) {
		t.Fatal("a nearly full disk has room")
	}
	tight := Worker{Alias: "mini", Metrics: mac(10, 2, 50)}
	if HasRoom(tight) {
		t.Fatal("14 GiB free of 64 is below a quarter")
	}
	loaded := Worker{Alias: "mini", Metrics: mac(10, 11.5, 20)}
	if HasRoom(loaded) {
		t.Fatal("load 11.5 on 14 cores has room")
	}
	if Slots(&tailnet.Metrics{CPUCount: 4, MemTotal: 8 * gib}) != 1 {
		t.Fatal("a small worker gets one slot")
	}
}

func TestOSOf(t *testing.T) {
	for name, want := range map[string]string{"macOS": PlatformMacOS, "Ubuntu": PlatformLinux, "Debian GNU/Linux": PlatformLinux, "Windows": "windows"} {
		if got := OSOf(&tailnet.Metrics{OSName: name}); got != want {
			t.Fatalf("%s: %s", name, got)
		}
	}
}

func TestLeasesCountAndExpire(t *testing.T) {
	home := t.TempDir()
	release, err := Acquire(home, Lease{Alias: "mini", Ref: "FEN-1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Acquire(home, Lease{Alias: "mini", Ref: "FEN-2"})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(ActiveByAlias(home)["mini"]); got != 2 {
		t.Fatalf("active %d", got)
	}
	status := tailnet.Status{Devices: []tailnet.Device{{ID: "a", Computer: &tailnet.Computer{Alias: "mini"}}, {ID: "b", Computer: &tailnet.Computer{Alias: "box"}}}}
	InUse(home, &status)
	if strings.Join(status.Devices[0].Computer.InUse, ",") != "FEN-1,FEN-2" || status.Devices[1].Computer.InUse != nil {
		t.Fatalf("in use %+v %+v", status.Devices[0].Computer, status.Devices[1].Computer)
	}
	release()
	second()
	if got := len(Active(home)); got != 0 {
		t.Fatalf("released leases still active: %d", got)
	}
	// A lease whose process ended without releasing (no lock held) is gone
	// at the next read.
	stale := filepath.Join(leaseDir(home), "stale.json")
	if err := os.WriteFile(stale, []byte(`{"alias":"mini"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if len(Active(home)) != 0 {
		t.Fatal("stale lease counted")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale lease kept")
	}
}

func registerWorkers(t *testing.T, home string, list string) {
	t.Helper()
	dir := filepath.Join(home, ".config", "fennec")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tailnet-computers.json"), []byte(list), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSurveyLeavesThisMacOutUnlessTurnedOn(t *testing.T) {
	home := t.TempDir()
	registerWorkers(t, home, `[{"id":"n1","name":"Mac mini","alias":"mini"}]`)
	device := "0123456789abcdef"
	ssh := filepath.Join(home, ".ssh", "fennec")
	os.MkdirAll(ssh, 0700)
	os.WriteFile(filepath.Join(ssh, device+".conf"), []byte("Host mac fennec-device-"+device+"\n"), 0600)
	sampled := map[string]bool{}
	var mu sync.Mutex
	sample := func(_ context.Context, _, alias string) (*tailnet.Metrics, error) {
		mu.Lock()
		sampled[alias] = true
		mu.Unlock()
		if alias == "" {
			return cloudAt(13, 20), nil
		}
		return mac(10, 2, 20), nil
	}
	_, workers := Survey(context.Background(), home, device, sample)
	if len(workers) != 1 || sampled["fennec-device-"+device] {
		t.Fatalf("This Mac used without the setting: %+v", workers)
	}
	if _, err := tailnet.SetThisMacWork(context.Background(), home, tailnet.Request{ID: tailnet.ThisMac, Work: true}); err != nil {
		t.Fatal(err)
	}
	_, workers = Survey(context.Background(), home, device, sample)
	if len(workers) != 2 || !workers[1].ThisMac || workers[1].OS != PlatformMacOS || !sampled["fennec-device-"+device] {
		t.Fatalf("This Mac not used after turning it on: %+v", workers)
	}
}

func TestDispatchThreadSpreadsAndRecords(t *testing.T) {
	home := t.TempDir()
	registerWorkers(t, home, `[{"id":"n1","name":"Mac mini","alias":"mini"},{"id":"n2","name":"Build box","alias":"box"},{"id":"n3","name":"Laptop","alias":"laptop"}]`)
	sample := func(_ context.Context, _, alias string) (*tailnet.Metrics, error) {
		switch alias {
		case "":
			return cloudAt(10, 30), nil
		case "mini":
			return mac(10, 2, 20), nil
		case "box":
			return linux(10, 2, 8), nil
		}
		return nil, errors.New("offline")
	}
	got := map[string]int{}
	for i := 0; i < 6; i++ {
		session := "s" + string(rune('a'+i))
		record := DispatchThread(context.Background(), home, "", session, "FEN-9", sample)
		got[record.Destination]++
		if a := LoadAssignment(home, session); a.Ref != "FEN-9" || a.Worker != record.Destination {
			t.Fatalf("assignment %+v for %+v", a, record)
		}
	}
	if got["laptop"] != 0 || got["mini"] == 0 || got["box"] == 0 {
		t.Fatalf("threads not spread over online workers: %v", got)
	}
	records, err := Read(home, time.Time{})
	if err != nil || len(records) != 6 {
		t.Fatalf("%d records, %v", len(records), err)
	}
	tallies := Stats(records)
	total := 0
	for _, tally := range tallies {
		total += tally.Threads
		if tally.Destination == "laptop" {
			t.Fatal("offline worker counted")
		}
	}
	if total != 6 {
		t.Fatalf("stats %+v", tallies)
	}
}

func TestDispatchThreadWithoutWorkers(t *testing.T) {
	home := t.TempDir()
	record := DispatchThread(context.Background(), home, "", "solo", "FEN-1", func(context.Context, string, string) (*tailnet.Metrics, error) {
		return cloudAt(4, 10), nil
	})
	if record.Destination != Cloud || record.Reason != ReasonThreadNoWorker {
		t.Fatalf("%+v", record)
	}
}

func TestOnlineButSilentWorkerIsBusy(t *testing.T) {
	silent := Worker{Alias: "mini", OS: PlatformMacOS, Online: true}
	plan := Decide(cloudAt(13, 20), PlatformLinux, []Worker{silent}, Need{Platform: PlatformAny})
	if plan.Destination != Deferred || plan.Reason != ReasonWorkersBusy {
		t.Fatalf("a worker Tailscale sees online but that did not answer in time: %+v", plan)
	}
	if w := AssignThread([]Worker{silent}); w.Alias != "mini" {
		t.Fatalf("thread not given to the online worker: %+v", w)
	}
}

func TestPendingDevInstallBlocksNormalAndReservedBuilds(t *testing.T) {
	worker := Worker{Alias: "mac", Metrics: mac(0, 0, 0), Online: true}
	worker.Metrics.DevInstallPending = true
	if HasRoom(worker) || ReservedRoom(worker) {
		t.Fatal("pending installation must block both admission lanes")
	}
	if got := Rank([]Worker{worker}, "")[0].State; got != "busy" {
		t.Fatalf("pending worker state = %q, want busy", got)
	}
	worker.Metrics.DevInstallPending = false
	if !HasRoom(worker) || !ReservedRoom(worker) {
		t.Fatal("admission did not recover after installation")
	}
}
