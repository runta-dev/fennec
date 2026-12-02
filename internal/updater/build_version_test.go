package updater

import "testing"

func TestStandaloneVersionUsesReleaseBuildIdentity(t *testing.T) {
	t.Setenv("FENNEC_UPDATE_CURRENT_VERSION", "")
	previous := BuildVersion
	BuildVersion = "0.5.99"
	t.Cleanup(func() { BuildVersion = previous })
	if got := BundleVersion(""); got != "0.5.99" {
		t.Fatalf("standalone version %s", got)
	}
	t.Setenv("FENNEC_UPDATE_CURRENT_VERSION", "0.5.100")
	if got := BundleVersion(""); got != "0.5.100" {
		t.Fatalf("override version %s", got)
	}
}
