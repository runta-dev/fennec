package cli

import (
	"errors"
	"fennec/internal/control"
	"testing"
)

func TestFenUpdatePrintsManualDownload(t *testing.T) {
	failure := &control.Fault{Code: "update_failed", Message: "Update could not be installed automatically. Download the latest version to update."}
	err := withManualDownload(failure, "https://runfennec.com/download/fennec/v0.2.200/Fennec-0.2.200-macos-arm64.dmg")
	want := failure.Message + "\nDownload the latest version: https://runfennec.com/download/fennec/v0.2.200/Fennec-0.2.200-macos-arm64.dmg"
	var fault *control.Fault
	if err == nil || err.Error() != want || !errors.As(err, &fault) {
		t.Fatalf("got %v", err)
	}
	if got := withManualDownload(failure, ""); got != error(failure) {
		t.Fatalf("no manual URL changed the error: %v", got)
	}
}
