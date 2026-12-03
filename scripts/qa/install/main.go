package main

import (
	"fennec/internal/board"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	project := flag.String("project", "", "Existing project ID")
	what := flag.String("what", "", "Localized inspection description")
	expect := flag.String("expect", "", "Localized cadence description")
	flag.Parse()
	if *project == "" {
		fail(fmt.Errorf("-project is required; run from the repository root"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fail(err)
	}
	source, err := os.ReadFile("scripts/qa/patrol/main.go")
	if err != nil {
		fail(err)
	}
	wrapper, err := os.ReadFile("scripts/qa/patrol.sh")
	if err != nil {
		fail(err)
	}
	store := board.Store{Home: home}
	watcher, err := store.UpdateWatcher(*project, "daily-e2e-ux", func(watcher *board.Watcher) {
		watcher.Watch.Run = "bash patrol.sh"
		watcher.Watch.Files = map[string]string{"patrol.sh": string(wrapper), "patrol.go": string(source)}
		watcher.Rev++
		now := time.Now()
		watcher.Changed = &now
		if *what != "" {
			watcher.What = *what
		}
		if *expect != "" {
			watcher.Expect = *expect
		}
		if watcher.Fix != nil {
			watcher.Fix.Title = watcher.Title
			base, _, _ := strings.Cut(watcher.Fix.Brief, "\n\nFEN-686 overrides")
			watcher.Fix.Brief = base + "\n\nFEN-686 overrides the earlier clean-user instructions for authenticated scenarios: follow scripts/qa/README.md and the persistent authenticated lane in daily-e2e-inspection knowledge. Reuse fennec-patrol with --persistent and its dedicated test account plus independent Integration isolated-v1 cloud computer. Verify the expected test identity and runtime before coverage. Never use the person's account, ask them to approve a test login, reset the VM, sign out, or issue a device code from an hourly inspection. Check login health at the start and record-auth in this routine's state directory; only the first reauth_required incident notifies the owner to restore test authentication using protected test credentials. If access is missing, report the exact missing permission instead of sending the person a login link. Fresh-install tests alone use disposable VMs; unavailable test authentication is skipped."
		}
	})
	if err != nil {
		fail(err)
	}
	fmt.Printf("Updated %s revision %d; retained schedule, history and state.\n", watcher.Name, watcher.Rev)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
