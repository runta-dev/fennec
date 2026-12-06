package engine_test

import (
	"context"
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"testing/quick"

	"fennec/cua/internal/engine"
	"fennec/cua/internal/protocol"
)

// The app inventory lists every process that shows a window but is not a
// listed app first, in front-to-back window order and once each, then the
// listed apps in their order, marked running when they own a window.
func TestPropertyAppsListUnlistedWindowOwnersFirst(t *testing.T) {
	check := func(seed int64) bool {
		r := rand.New(rand.NewSource(seed))
		names := []string{"TextEdit", "Finder", "Notes", "Safari", "Mail", "osascript", "Spotlight", "Calculator"}
		r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		listed := names[:r.Intn(5)]
		var apps []protocol.AppInfo
		for i, name := range listed {
			apps = append(apps, protocol.AppInfo{Name: name, BundleID: "id." + name, PID: r.Intn(2) * (100 + i), Running: r.Intn(4) == 0})
		}
		var windows []protocol.Window
		for i := r.Intn(7); i > 0; i-- {
			name := names[r.Intn(len(names))]
			switch r.Intn(4) {
			case 0:
				name = strings.ToUpper(name)
			case 1:
				name = ""
			}
			windows = append(windows, protocol.Window{App: name, PID: 500 + r.Intn(50)})
		}
		want := []protocol.AppInfo{}
		seen := map[string]bool{}
		for _, a := range apps {
			seen[strings.ToLower(a.Name)] = true
		}
		for _, w := range windows {
			if key := strings.ToLower(w.App); w.App != "" && !seen[key] {
				seen[key] = true
				want = append(want, protocol.AppInfo{Name: w.App, PID: w.PID, Running: true})
			}
		}
		for _, a := range apps {
			for _, w := range windows {
				if strings.EqualFold(w.App, a.Name) && w.App != "" {
					a.Running = true
					if a.PID == 0 {
						a.PID = w.PID
					}
				}
			}
			want = append(want, a)
		}
		e := &engine.Engine{Impl: map[string]engine.Tool{
			protocol.ToolObserve: func(context.Context, *engine.Call, json.RawMessage) (any, *protocol.Error) {
				return &protocol.ObserveResult{Windows: append([]protocol.Window(nil), windows...)}, nil
			},
		}}
		lister := func(context.Context) ([]protocol.AppInfo, error) {
			return append([]protocol.AppInfo(nil), apps...), nil
		}
		v, perr := e.AppsTool(lister)(context.Background(), nil, json.RawMessage(`{}`))
		if perr != nil {
			t.Logf("apps: %v", perr)
			return false
		}
		got := v.(protocol.AppsResult).Apps
		if !reflect.DeepEqual(got, want) {
			t.Logf("listed %+v, windows %+v:\ngot  %+v\nwant %+v", apps, windows, got, want)
			return false
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 300, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}
