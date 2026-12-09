package account

import (
	"context"
	"time"

	"fennec/internal/telemetry"
)

const (
	// Login timeout reasons recorded in operation_finished's step field (FEN-1113).
	// website/deploy/telemetry-schema.json enums.step must list each value.
	loginTimeoutCodeExpired = "code_expired"
	loginTimeoutPollNetwork = "poll_network"
	loginTimeoutOther       = "other"

	// Who ended a canceled sign-in, recorded in step (FEN-1219): the app's
	// Cancel (or `fen`, iOS), Deny on the Runta page in the browser
	// (access_denied), or an uninstall stopping the sign-in.
	loginCanceledApp       = "app"
	loginCanceledDenied    = "denied"
	loginCanceledUninstall = "uninstall"
)

// loginTiming is the sign-in being timed for telemetry's login operation.
type loginTiming struct {
	epoch         uint64
	method        string
	started       time.Time
	timeoutReason string
	cancelReason  string
	// polling: the code came back and the browser link was handed to the
	// app; polls: how many token polls Runta answered since (FEN-1219).
	polling bool
	polls   int
}

func (m *Manager) beginLoginLocked(epoch uint64, method string) {
	if method == "" {
		method = "browser"
	}
	m.login = loginTiming{epoch: epoch, method: method, started: time.Now()}
	telemetry.Onboarding("sign_in", "start", "", nil)
}

func (m *Manager) setLoginTimeoutReason(epoch uint64, reason string) {
	m.mu.Lock()
	if m.login.epoch == epoch && !m.login.started.IsZero() {
		m.login.timeoutReason = reason
	}
	m.mu.Unlock()
}

// loginPolling marks that the sign-in for epoch has its code and is waiting
// for the browser: from here the app shows the code and opens the link.
func (m *Manager) loginPolling(epoch uint64) {
	m.mu.Lock()
	if m.login.epoch == epoch && !m.login.started.IsZero() {
		m.login.polling = true
	}
	m.mu.Unlock()
}

// loginPollAnswered counts a token poll Runta answered for epoch.
func (m *Manager) loginPollAnswered(epoch uint64) {
	m.mu.Lock()
	if m.login.epoch == epoch && !m.login.started.IsZero() {
		m.login.polls++
	}
	m.mu.Unlock()
}

// CancelAuthorizationForUninstall is CancelAuthorization for an uninstall,
// so the canceled sign-in is not counted as one the person canceled.
func (m *Manager) CancelAuthorizationForUninstall(ctx context.Context) error {
	m.mu.Lock()
	epoch := m.login.epoch
	if !m.login.started.IsZero() {
		m.login.cancelReason = loginCanceledUninstall
	}
	m.mu.Unlock()
	err := m.CancelAuthorization(ctx)
	if err != nil {
		m.mu.Lock()
		if m.login.epoch == epoch {
			m.login.cancelReason = ""
		}
		m.mu.Unlock()
	}
	return err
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
			fields["step"] = loginCancelStep(code, login.cancelReason)
		}
		// FEN-1219: no attempts = it ended before the code came back (the
		// browser was never opened); 0 = code shown, no poll answered yet.
		if login.polling {
			fields["attempts"] = login.polls
		}
	}
	action := "success"
	if code != "" {
		action = "failed"
	}
	if fields["error"] == "canceled" {
		action = "cancel"
	}
	detail := telemetry.Fields{"duration_ms": fields["duration_ms"]}
	if kind, ok := fields["error"]; ok {
		detail["error"] = kind
	}
	telemetry.Onboarding("sign_in", action, "", detail)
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

func loginCancelStep(code, reason string) string {
	switch {
	case code == "access_denied":
		return loginCanceledDenied
	case reason == loginCanceledUninstall:
		return loginCanceledUninstall
	default:
		return loginCanceledApp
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
