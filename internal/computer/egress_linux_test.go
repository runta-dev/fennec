package computer

import (
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeNft struct {
	mu      sync.Mutex
	scripts []string
}

func (f *fakeNft) run(script string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scripts = append(f.scripts, script)
	return nil
}

func (f *fakeNft) count(word string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, script := range f.scripts {
		if strings.Contains(script, word) {
			n++
		}
	}
	return n
}

func TestEgressPriorityPolicesOthersWhileOperating(t *testing.T) {
	nft := &fakeNft{}
	priority := &egressPriority{rate: 250_000, run: nft.run, device: func() string { return "eth0" }}
	now := time.Now()
	priority.touch(now)
	priority.touch(now.Add(time.Second))
	if nft.count("limit rate over 250000 bytes/second") != 1 {
		t.Fatalf("policer installed %d times, want once: %q", nft.count("limit rate"), nft.scripts)
	}
	script := nft.scripts[0]
	if !strings.Contains(script, `oifname "eth0" tcp sport 22 accept`) || strings.Index(script, "sport 22 accept") > strings.Index(script, "limit rate") {
		t.Fatalf("the resident stream must be exempt before the policer: %s", script)
	}
	// Input keeps it; expiry after the hold removes it.
	priority.mu.Lock()
	priority.until = time.Now().Add(-time.Millisecond)
	priority.mu.Unlock()
	priority.expire()
	if nft.count("delete table ip fennec_screen") != 1 || priority.active {
		t.Fatalf("policer not removed after the hold: %q", nft.scripts)
	}
	priority.touch(time.Now())
	priority.close()
	if nft.count("delete table") != 2 || priority.active {
		t.Fatal("close must remove an active policer")
	}
}

func TestEgressPriorityStaysWhileInputContinues(t *testing.T) {
	nft := &fakeNft{}
	priority := &egressPriority{rate: 1000, run: nft.run, device: func() string { return "eth0" }}
	priority.touch(time.Now())
	priority.mu.Lock()
	priority.until = time.Now().Add(time.Hour)
	priority.mu.Unlock()
	priority.expire()
	if !priority.active || nft.count("delete table") != 0 {
		t.Fatal("expired early while the person is still operating")
	}
	priority.close()
}

func TestEgressPriorityDisabledDoesNothing(t *testing.T) {
	nft := &fakeNft{}
	priority := &egressPriority{disable: true, run: nft.run, device: func() string { return "eth0" }}
	priority.reset()
	priority.touch(time.Now())
	priority.close()
	var nilPriority *egressPriority
	nilPriority.touch(time.Now())
	if len(nft.scripts) != 0 {
		t.Fatal("a disabled policer must not run nft")
	}
}
