package account

import (
	"time"

	"fennec/internal/telemetry"
)

const (
	// Login timeout reasons recorded in operation_finished's step field (FEN-1113).
	// website/deploy/telemetry-schema.json enums.step must list each value.
	loginTimeoutCodeExpired = "code_expired"
	loginTimeoutPollNetwork = "poll_network"
	loginTimeoutOther       = "other"
)

// loginTiming is the sign-in being timed for telemetry's login operation.
type loginTiming struct {
	epoch         uint64
	method        string
	started       time.Time
	timeoutReason string
}

func (m *Manager) beginLoginLocked(epoch uint64, method string) {
	if method == "" {
		method = "browser"
	}
	m.login = loginTiming{epoch: epoch, method: method, started: time.Now()}
}

func (m *Manager) setLoginTimeoutReason(epoch uint64, reason string) {
	m.mu.Lock()
	if m.login.epoch == epoch && !m.login.started.IsZero() {
		m.login.timeoutReason = reason
	}
	m.mu.Unlock()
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
		case "timeout":
			fields["outcome"] = "timeout"
			fields["step"] = loginTimeoutStep(login.timeoutReason)
		case "canceled":
			fields["outcome"] = "canceled"
		}
	}
	if code == "" {
		// FEN-1115: the funnel's first step, joined to the next by account ID.
		telemetry.RecordWhenSignedIn("operation_finished", fields)
		return
	}
	telemetry.Record("operation_finished", fields)
}

func loginTimeoutStep(reason string) string {
	switch reason {
	case loginTimeoutCodeExpired, loginTimeoutPollNetwork, loginTimeoutOther:
		return reason
	default:
		return loginTimeoutOther
	}
}

func loginErrorKind(code string) string {
	switch code {
	case "canceled", "access_denied":
		return "canceled"
	case "authorization_expired":
		return "timeout"
	case "authorization_failed", "organization_unavailable", "account_deletion_pending", "credential_creation_failed",
		"access_approval_required", "account_access_blocked", "session_expired", "invalid_email_code",
		"apple_email_required", "apple_session_email_required":
		return "auth"
	case "credential_save_failed", "credentials_unavailable":
		return "disk"
	case "network_unavailable":
		return "network"
	}
	return "unknown"
}
