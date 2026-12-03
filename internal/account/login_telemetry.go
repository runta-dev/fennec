package account

import (
	"time"

	"fennec/internal/telemetry"
)

// loginTiming is the sign-in being timed for telemetry's login operation.
type loginTiming struct {
	epoch   uint64
	method  string
	started time.Time
}

func (m *Manager) beginLoginLocked(epoch uint64, method string) {
	if method == "" {
		method = "browser"
	}
	m.login = loginTiming{epoch: epoch, method: method, started: time.Now()}
}

// endLoginLocked records how the sign-in begun for epoch ended: code is ""
// when it worked, or the failure code shown to the person, which is reduced
// to a kind here (the code and its detail are not sent).
func (m *Manager) endLoginLocked(epoch uint64, code string) {
	login := m.login
	if login.started.IsZero() || login.epoch != epoch {
		return
	}
	m.login = loginTiming{}
	fields := telemetry.Fields{"op": "login", "method": login.method, "duration_ms": time.Since(login.started).Milliseconds(), "outcome": "ok"}
	if code != "" {
		fields["outcome"], fields["error"] = "failed", loginErrorKind(code)
		switch fields["error"] {
		case "timeout", "canceled":
			fields["outcome"] = fields["error"]
		}
	}
	telemetry.Record("operation_finished", fields)
}

func loginErrorKind(code string) string {
	switch code {
	case "canceled", "access_denied":
		return "canceled"
	case "authorization_expired":
		return "timeout"
	case "authorization_failed", "organization_unavailable", "account_deletion_pending", "credential_creation_failed":
		return "auth"
	case "credential_save_failed":
		return "disk"
	}
	return "unknown"
}
