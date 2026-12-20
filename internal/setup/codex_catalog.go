package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// RefreshCodexCatalog lets Codex authenticate and update its own cache.
// debug models can print a bundled fallback even on a failed refresh, so
// never import stdout or treat process success alone as a fresh catalog.
func RefreshCodexCatalog(ctx context.Context, home string) error {
	root, _, err := NativeAccountRoot(home, "codex")
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "codex")
	if err := validateNativeLoginDirectory(home, dir); err != nil {
		return err
	}
	bin := filepath.Join(home, ".local/fennec/node/bin")
	base := []string{"HOME=" + home, "PATH=" + bin + ":" + os.Getenv("PATH")}
	for _, key := range nativeLoginSystemEnvKeys {
		if value := os.Getenv(key); value != "" {
			base = append(base, key+"="+value)
		}
	}
	env, err := NativeAgentEnvironmentWithBase(home, "codex", base)
	if err != nil {
		return err
	}
	cache := filepath.Join(dir, "models_cache.json")
	before, _ := os.Stat(cache)
	step, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(step, filepath.Join(bin, "codex"), "debug", "models")
	cmd.Dir, cmd.Env = dir, env
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Codex catalog refresh failed: %w", err)
	}
	after, err := os.Stat(cache)
	if err != nil || before != nil && os.SameFile(before, after) && before.ModTime() == after.ModTime() {
		return fmt.Errorf("Codex did not update its model cache. Check the cloud Codex sign-in and connection")
	}
	raw, err := readNativeFile(cache)
	var catalog struct {
		Models []json.RawMessage `json:"models"`
	}
	if err != nil || json.Unmarshal(raw, &catalog) != nil || len(catalog.Models) == 0 {
		return fmt.Errorf("Codex returned an empty or invalid model cache")
	}
	return nil
}
