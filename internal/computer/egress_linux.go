package computer

import (
	"bufio"
	"bytes"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Screen-first egress (FEN-708).
//
// A Runta cloud computer's egress is capped (4 Mbit/s) by one FIFO on the
// host. Agents' uploads keep that queue full, so the resident stream that
// carries the browser's screen to the Mac waited ~170 ms per packet behind
// them, lost ~2% of its packets, and a page change took seconds to arrive.
// Nothing in the guest can reorder the host's queue, but the guest can keep
// it from filling: while someone operates a cloud browser, every other sender
// is policed to defaultOtherEgress, leaving the rest of the cap to the resident
// stream (sshd, TCP source port 22). The policer goes away screenHold after
// the last key or pointer event, so agents only slow down while a person is
// driving the screen. Read-only previews send no input and never trigger it.
const (
	egressTable = "fennec_screen"
	screenHold  = 20 * time.Second
	// 1.2 Mbit/s, under a third of the 4 Mbit/s profile: at half the cap a
	// repainted page (~120 KB) still took ~1.1 s at p95 (FEN-708).
	// FENNEC_COMPUTER_OTHER_EGRESS (bytes/s, 0 disables) overrides it.
	defaultOtherEgress = 150_000
)

type egressPriority struct {
	mu      sync.Mutex
	active  bool
	until   time.Time
	timer   *time.Timer
	rate    int
	run     func(script string) error
	device  func() string
	warned  bool
	disable bool
}

func newEgressPriority() *egressPriority {
	rate := defaultOtherEgress
	if value := os.Getenv("FENNEC_COMPUTER_OTHER_EGRESS"); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed >= 0 {
			rate = parsed
		}
	}
	_, lookErr := exec.LookPath("nft")
	return &egressPriority{rate: rate, run: runNft, device: defaultRouteDevice,
		disable: rate == 0 || os.Geteuid() != 0 || lookErr != nil}
}

// reset removes a policer a previous service left behind.
func (p *egressPriority) reset() {
	if p == nil || p.disable {
		return
	}
	p.run(deleteScript())
}

// touch records user input: it installs the policer if needed and keeps it
// until screenHold after the last call.
func (p *egressPriority) touch(now time.Time) {
	if p == nil || p.disable {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.until = now.Add(screenHold)
	if p.active {
		return
	}
	device := p.device()
	if device == "" {
		return
	}
	if err := p.run(policeScript(device, p.rate)); err != nil {
		if !p.warned {
			log.Printf("computer: screen-first egress unavailable: %v", err)
			p.warned = true
		}
		return
	}
	p.active = true
	p.schedule(screenHold)
}

func (p *egressPriority) schedule(after time.Duration) {
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(after, p.expire)
}

func (p *egressPriority) expire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.active {
		return
	}
	if left := time.Until(p.until); left > 0 {
		p.schedule(left)
		return
	}
	p.release()
}

func (p *egressPriority) release() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.active {
		p.run(deleteScript())
		p.active = false
	}
}

// close removes the policer now.
func (p *egressPriority) close() {
	if p == nil || p.disable {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.release()
}

func policeScript(device string, rate int) string {
	// "add" then "flush" keeps the script idempotent. The burst lets an
	// agent's request start without a drop.
	return fmt.Sprintf(`add table ip %[1]s
flush table ip %[1]s
add chain ip %[1]s out { type filter hook output priority 0; policy accept; }
add rule ip %[1]s out oifname %[2]q tcp sport 22 accept
add rule ip %[1]s out oifname %[2]q limit rate over %[3]d bytes/second burst %[4]d bytes drop
`, egressTable, device, rate, max(rate/2, 64<<10))
}

func deleteScript() string {
	return fmt.Sprintf("add table ip %[1]s\ndelete table ip %[1]s\n", egressTable)
}

func runNft(script string) error {
	command := exec.Command("nft", "-f", "-")
	command.Stdin = strings.NewReader(script)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, bytes.TrimSpace(output))
	}
	return nil
}

// defaultRouteDevice is the interface of the IPv4 default route.
func defaultRouteDevice() string {
	file, err := os.Open("/proc/net/route")
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) > 2 && fields[1] == "00000000" && fields[0] != "Iface" {
			return fields[0]
		}
	}
	return ""
}
