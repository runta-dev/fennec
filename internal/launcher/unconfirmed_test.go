package launcher

import (
	"strings"
	"testing"
)

// FEN-534: the request ID goes to the log, never into what the person reads,
// and the message says what to do next.
func TestUnconfirmedKeepsRequestIDOutOfTheMessage(t *testing.T) {
	var logged []string
	previous := logUnconfirmed
	logUnconfirmed = func(intent LaunchIntent, resume bool, detail string) {
		logged = append(logged, intent.RequestID+" "+detail)
	}
	defer func() { logUnconfirmed = previous }()
	intent := LaunchIntent{RequestID: "2a8b8137d9ab3ea863abfc23581ca7ec", Agent: "agy"}
	for _, test := range []struct {
		err  error
		want string
	}{
		{unconfirmed(intent, true, "stream ended before a receipt"), unconfirmedAttachMessage},
		{unconfirmed(intent, false, "broker reply unreadable"), unconfirmedLaunchMessage},
		{remoteFailure(intent, true, "terminal connection lost; reconnect to existing session"), unconfirmedAttachMessage},
		{remoteFailure(intent, true, "Update Fennec to use local cloud hooks"), "Update Fennec to use local cloud hooks"},
	} {
		if test.err.Error() != test.want {
			t.Errorf("message %q, want %q", test.err, test.want)
		}
		if strings.Contains(test.err.Error(), intent.RequestID) {
			t.Errorf("message %q shows the request ID", test.err)
		}
	}
	if len(logged) != 4 || !strings.Contains(logged[2], "2a8b8137d9ab3ea863abfc23581ca7ec terminal connection lost") {
		t.Fatalf("log lines %q", logged)
	}
}
