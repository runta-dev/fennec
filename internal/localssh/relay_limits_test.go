package localssh

import (
	"strings"
	"testing"
	"time"
)

func TestRelayExecLimitFor(t *testing.T) {
	if got := relayExecLimitFor("make test"); got != 10*time.Minute {
		t.Fatalf("ordinary command limit = %s", got)
	}
	if got := relayExecLimitFor(BuildExecPrefix + "sh -c 'make'"); got != BuildExecLimit {
		t.Fatalf("worker command limit = %s", got)
	}
	if got := relayExecLimitFor("echo " + BuildExecPrefix); got != 10*time.Minute {
		t.Fatalf("prefix must start the command, got %s", got)
	}
	notice := relayTimeoutNotice(10 * time.Minute)
	if !strings.HasPrefix(notice, RelayTimeoutMarker) || !strings.Contains(notice, "10 min") {
		t.Fatalf("notice = %q", notice)
	}
	if !strings.Contains(relayTimeoutNotice(BuildExecLimit), "6 h") {
		t.Fatal("build notice should name hours")
	}
}
