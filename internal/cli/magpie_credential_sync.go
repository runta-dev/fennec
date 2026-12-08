package cli

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fennec/internal/cloudops"
	"fennec/internal/launchprofile"
	"fennec/internal/setup"
	"fmt"
	"path/filepath"
	"time"
)

type magpieCredentialSync struct {
	last   string
	gather func() (map[string]string, error)
	push   func(context.Context, map[string]string) error
}

func magpieCredentialDigest(files map[string]string) (string, error) {
	content := map[string]string{}
	for name, encoded := range files {
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return "", err
		}
		// Magpie's last-seen timestamp and JSON formatting are not changes to
		// account material. This is the same normalization preparation uses.
		content[name] = string(preparationCredentialContent(name, data))
	}
	data, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (syncer *magpieCredentialSync) step(ctx context.Context) error {
	files, err := syncer.gather()
	if err != nil {
		return err
	}
	digest, err := magpieCredentialDigest(files)
	if err != nil {
		return err
	}
	if digest == syncer.last {
		return nil
	}
	if len(files) == 0 {
		syncer.last = digest
		return nil
	} // Absence never deletes cloud accounts.
	if err = syncer.push(ctx, files); err != nil {
		return err
	}
	syncer.last = digest
	return nil
}

func (s *daemonServices) startMagpieCredentialSync(ctx context.Context, epoch uint64) {
	paths := []string{connectionWakePath(s.home)}
	for _, name := range []string{"providers.json", "logins.json", "plugin-auth.json"} {
		paths = append(paths, filepath.Join(s.home, ".config/magpie", name))
	}
	changes := setup.WatchFiles(ctx, paths, time.Minute)
	// Provider sync consent: only allowed providers the cloud routes use.
	syncer := magpieCredentialSync{gather: func() (map[string]string, error) {
		s.mu.Lock()
		user := s.user
		s.mu.Unlock()
		return scopedMagpieCredentials(s.home, user)
	}}
	// FEN-472: no digest is taken at start, so the first step sends the
	// Mac's stores once per daemon start. The cloud's merge is idempotent,
	// and a sign-in it could not take before (a revoked cloud copy) or an
	// account removed on the Mac reaches it without waiting for the next
	// edit. Watch before reading to retain start-time edits.
	syncer.push = func(ctx context.Context, files map[string]string) error {
		if !newDesktopSettings(s.home).value.Magpie {
			return fmt.Errorf("gateway disabled")
		}
		s.mu.Lock()
		channel, current, ready := s.channel, s.epoch, s.brokerReady
		s.mu.Unlock()
		if current != epoch || channel == nil || !ready {
			return fmt.Errorf("cloud is reconnecting")
		}
		transport := channel.peekAlive()
		if transport == nil || !transport.Supports("magpie_credentials_sync") {
			return fmt.Errorf("credential sync unavailable")
		}
		step, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		started := time.Now()
		data, err := transport.Operate(step, cloudops.Operation{Kind: "magpie_credentials_sync", MagpieCredentials: files})
		if err != nil {
			return err
		}
		var report setup.CredentialMigrationReport
		if json.Unmarshal(data, &report) != nil || report.Received != len(files) {
			return fmt.Errorf("credential sync unconfirmed")
		}
		launchprofile.Record("credential_sync.magpie", started, time.Since(started))
		return nil
	}
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		syncer.run(ctx, changes, func() bool { return newDesktopSettings(s.home).value.Magpie })
	}()
}

// run steps once at start, then whenever a store changes (kqueue/inotify
// through setup.WatchFiles, whose own stat check is the safety net). It
// sleeps otherwise: no timer reads the stores while nothing changes
// (FEN-472; it re-read them every 5 s). A failed step (cloud reconnecting)
// is retried after retryMagpieSync; while the gateway is off, its setting
// is looked at again every disabledMagpieCheck, so turning it on syncs.
func (syncer *magpieCredentialSync) run(ctx context.Context, changes <-chan struct{}, enabled func() bool) {
	again := time.NewTimer(0) // the first step, at once
	defer again.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-again.C:
		case _, ok := <-changes:
			if !ok {
				changes = nil
				continue
			}
			// Merge atomic replacements and bursts from a single sign-in.
			if !sleepContext(ctx, 150*time.Millisecond) {
				return
			}
		}
		again.Stop()
		switch {
		case !enabled():
			again.Reset(disabledMagpieCheck)
		case syncer.step(ctx) != nil:
			// Pending content survives an outage; no background UI errors.
			again.Reset(retryMagpieSync)
		}
	}
}

const (
	retryMagpieSync     = 5 * time.Second
	disabledMagpieCheck = time.Minute
)
