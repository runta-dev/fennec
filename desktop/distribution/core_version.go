// Package distribution exposes desktop/distribution/core-version to Go.
//
// core-version is the one place the herdr-core (hc) release is pinned. The
// cloud installs exactly that release (internal/setup.HerdrSetupScript),
// Fennec.app bundles the desktop/vendor/herdr-core submodule, which must be
// tagged at it (scripts/build-macos.sh checks), and Desktop treats it as the
// oldest core it works with (desktop/src/hc.rs core_min). Change the version
// here, move the submodule to the same tag and update the cloud checksums in
// internal/setup/herdr.go together; tests fail when they disagree.
package distribution

import (
	_ "embed"
	"strings"
)

//go:embed core-version
var coreVersion string

// CoreVersion is the pinned herdr-core release, e.g. "0.1.21".
func CoreVersion() string { return strings.TrimSpace(coreVersion) }
