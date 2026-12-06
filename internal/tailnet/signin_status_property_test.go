package tailnet

import (
	"context"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// While a sign-in is under way and tailscaled is not running, the status
// never shows a login error left over from an earlier attempt, and a
// NeedsLogin without a login URL reads as starting.
func TestPropertySignInInProgressHidesStaleLoginErrors(t *testing.T) {
	home := t.TempDir()
	p := paths{home}
	if err := os.MkdirAll(p.bin(), 0o700); err != nil {
		t.Fatal(err)
	}
	backendFile := filepath.Join(home, "backend.json")
	script := "#!/bin/sh\nfor a; do case $a in status) cat '" + backendFile + "'; exit 0;; version) echo 1.80.0; exit 0;; esac; done\n"
	for _, binary := range []string{p.tailscale(), p.tailscaled()} {
		if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		stage := proptest.Pick(r, "installing", "starting", "login")
		if err := writeJob(p, job{Stage: stage, PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}
		b := backend{BackendState: proptest.Pick(r, "NeedsLogin", "NeedsMachineAuth", "Starting", "Stopped", "NoState")}
		if r.Intn(2) == 0 {
			b.AuthURL = "https://login.tailscale.com/a/" + proptest.Word(r, 10)
		}
		for range r.Intn(3) {
			b.Health = append(b.Health, proptest.Pick(r,
				"login error: register request: unexpected HTTP response: 400",
				"Login error: all connection attempts failed",
				"register request: 403 forbidden",
				"not connected to home DERP region"))
		}
		raw, _ := json.Marshal(b)
		if err := os.WriteFile(backendFile, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"NeedsLogin": "starting", "NeedsMachineAuth": "needs_approval", "Starting": "starting", "Stopped": "starting", "NoState": "starting"}[b.BackendState]
		if b.BackendState == "NeedsLogin" && b.AuthURL != "" {
			want = "needs_login"
		}
		if stage != "login" {
			want = stage
		}
		status := ReadStatus(context.Background(), home, false)
		if status.Error != "" || status.Detail != "" || status.State != want {
			t.Fatalf("stage %s, backend %+v: state %q error %q detail %q, want state %q and no error", stage, b, status.State, status.Error, status.Detail, want)
		}
	})
}
