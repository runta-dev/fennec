package account

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

func loginFailureDiagnostic(stage string, err error) string {
	reason := "request_failed"
	status := 0
	if err == nil {
		reason = "incomplete_response"
	}
	var rejected loginRejected
	if errors.As(err, &rejected) {
		status = rejected.status
		reason = "request_rejected"
		switch rejected.code {
		case "validation_failed", "bad_jwt", "provider_disabled", "invalid_credentials", "over_request_rate_limit", "user_banned", "unexpected_failure", "identity_already_exists", "signup_disabled", "access_approval_required", "account_access_blocked":
			reason = rejected.code
		}
		message := strings.ToLower(rejected.message)
		switch {
		case message == "email is invalid" || message == "email is required":
			reason = "email_required"
		case strings.Contains(message, "unacceptable audience"):
			reason = "audience_mismatch"
		case strings.Contains(message, "nonces mismatch"):
			reason = "nonce_mismatch"
		case strings.Contains(message, "nonce") && strings.Contains(message, "both exist"):
			reason = "nonce_missing"
		case strings.Contains(message, "bad id token"):
			reason = "invalid_id_token"
		}
	}
	return fmt.Sprintf("stage=%s http=%d code=%s time=%s", stage, status, reason, time.Now().Format(time.RFC3339))
}
