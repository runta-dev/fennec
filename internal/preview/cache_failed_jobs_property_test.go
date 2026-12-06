package preview

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"path"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"fennec/internal/proptest"
)

// Downloads that failed over a minute ago never use up the background
// download budget: a background request starts as long as fewer than 16
// downloads are running or failed recently.
func TestPropertyStaleFailedPreviewJobsFreeBackgroundSlots(t *testing.T) {
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		stale, busy := r.Intn(17), r.Intn(20)
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			asked := map[string]bool{}
			holding := false
			release := make(chan struct{})
			cache := &Cache{Root: t.TempDir(), Client: func(context.Context) (*http.Client, func(), error) {
				return &http.Client{Transport: cacheTransport(func(request *http.Request) (*http.Response, error) {
					mu.Lock()
					asked[path.Base(request.URL.Path)] = true
					hold := holding
					mu.Unlock()
					if hold {
						<-release
					}
					return nil, errors.New("offline")
				})}, func() {}, nil
			}}
			request := func(ref string, foreground bool) {
				if _, err := cache.Request(context.Background(), "amber-cedar", ref, foreground); err != nil {
					t.Fatal(err)
				}
			}
			ref := func(i int) string { return fmt.Sprintf("pv_%032x", i) }
			for i := range stale {
				request(ref(i), false)
			}
			synctest.Wait()
			time.Sleep(time.Minute + time.Second)
			mu.Lock()
			holding = true
			mu.Unlock()
			for i := range busy {
				request(ref(100+i), true)
			}
			target := ref(1000)
			request(target, false)
			synctest.Wait()
			mu.Lock()
			started := asked[target]
			mu.Unlock()
			close(release)
			if started != (busy < 16) {
				t.Fatalf("%d stale failures and %d running: started=%v", stale, busy, started)
			}
		})
	})
}
