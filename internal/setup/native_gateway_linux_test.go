//go:build linux

package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/gateway"
)

// FEN-902: native agents keep their own accounts, but the owner agent
// answers only through the cloud computer's Magpie, which serves those same
// sign-ins. Switching agents to native must leave an installed gateway on;
// it used to write gateway-enabled=false, and the health timer then drained
// Magpie, leaving the owner with nothing to answer with.
func TestNativeAgentModeKeepsTheGatewayOn(t *testing.T) {
	home := t.TempDir()
	units := t.TempDir()
	t.Cleanup(gateway.UseUnitDirForTest(units))
	unit := "[Service]\nEnvironment=\"HOME=" + home + "\"\n"
	if err := os.WriteFile(filepath.Join(units, gateway.Service), []byte(unit), 0644); err != nil {
		t.Fatal(err)
	}
	enabled := filepath.Join(home, ".config/fennec/gateway-enabled")
	if err := os.MkdirAll(filepath.Dir(enabled), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(enabled, []byte("true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureAgentMode(home, true); err != nil {
		t.Fatal(err)
	}
	if !NativeAgentMode(home) {
		t.Fatal("agents are not native")
	}
	if b, _ := os.ReadFile(enabled); strings.TrimSpace(string(b)) != "true" {
		t.Fatalf("native mode turned the gateway off: %q", b)
	}
}
