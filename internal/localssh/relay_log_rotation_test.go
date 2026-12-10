package localssh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingRelayLogRotatesAtCap(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	logger := newRotatingRelayLog(logPath, 128)
	defer logger.Close()

	for i := 0; i < 6; i++ {
		logger.WriteLine("2026-12-11T00:00:00Z " + strings.Repeat("a", 40) + "\n")
	}

	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("expected active log file: %v", err)
	}
	rot, err := os.ReadFile(logPath + ".1")
	if err != nil {
		t.Fatalf("expected rotated log.1: %v", err)
	}
	if len(rot) < 128 {
		t.Fatalf("expected rotated log.1 >= 128 bytes, got %d", len(rot))
	}
}
