package cli

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const sessionPrewarmTimeout = 90 * time.Second

var sessionPrewarmRunning sync.Mutex

// startSessionPrewarm copies the terminal artifacts out of the staged
// application into a private directory, then uploads them from a goroutine
// with its own deadline. Staging never waits on the upload, the staged tree
// is never read while it runs, and no failure is reported to the caller.
func startSessionPrewarm(artifacts string, prewarm func(ctx context.Context, artifacts string) error) {
	startSessionPrewarmDone(artifacts, prewarm, nil)
}

// startSessionPrewarmDone is startSessionPrewarm with a hook that runs after
// the goroutine has removed its private copy. It reports whether a prewarm
// was started.
func startSessionPrewarmDone(artifacts string, prewarm func(ctx context.Context, artifacts string) error, done func()) bool {
	if !sessionPrewarmRunning.TryLock() {
		log.Printf("session service update prewarm skipped: another prewarm is running")
		return false
	}
	private, err := copyPrewarmArtifacts(artifacts)
	if err != nil {
		sessionPrewarmRunning.Unlock()
		log.Printf("session service update prewarm deferred: %v", err)
		return false
	}
	go func() {
		defer func() {
			if done != nil {
				defer done()
			}
			os.RemoveAll(private)
			sessionPrewarmRunning.Unlock()
		}()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("session service update prewarm deferred: panic: %v", r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), sessionPrewarmTimeout)
		defer cancel()
		if err := prewarm(ctx, private); err != nil {
			log.Printf("session service update prewarm deferred: %v", err)
		}
	}()
	return true
}

// copyPrewarmArtifacts copies only the fennec-terminal-linux-* files into a
// fresh 0700 directory outside the staged application.
func copyPrewarmArtifacts(artifacts string) (string, error) {
	entries, err := os.ReadDir(artifacts)
	if err != nil {
		return "", err
	}
	private, err := os.MkdirTemp("", "fennec-prewarm-")
	if err != nil {
		return "", err
	}
	copied := 0
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "fennec-terminal-linux-") || !entry.Type().IsRegular() {
			continue
		}
		if err := copyPrewarmFile(filepath.Join(artifacts, entry.Name()), filepath.Join(private, entry.Name())); err != nil {
			os.RemoveAll(private)
			return "", err
		}
		copied++
	}
	if copied == 0 {
		os.RemoveAll(private)
		return "", fmt.Errorf("no terminal service artifacts to prewarm")
	}
	return private, nil
}

func copyPrewarmFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
