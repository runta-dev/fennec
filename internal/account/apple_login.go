package account

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

func (m *Manager) AppleNonce(epoch uint64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.appleAttemptValid(epoch) {
		return ""
	}
	digest := sha256.Sum256([]byte(m.native.verifier))
	return hex.EncodeToString(digest[:])
}

func (m *Manager) appleAttemptValid(epoch uint64) bool {
	return m.native != nil && m.native.appleNative && m.state.Status == "authorizing" &&
		m.state.Epoch == epoch && !m.native.callbackUsed && time.Now().Before(m.native.expires)
}

func (m *Manager) CompleteApple(identityToken string, epoch uint64) bool {
	if strings.TrimSpace(identityToken) == "" || len(identityToken) > 16384 {
		return false
	}
	m.mu.Lock()
	if !m.appleAttemptValid(epoch) {
		m.mu.Unlock()
		return false
	}
	attempt := m.native
	attempt.callbackUsed = true
	ctx := m.session
	m.mu.Unlock()
	go m.exchangeApple(ctx, epoch, attempt, identityToken)
	return true
}

func (m *Manager) exchangeApple(parent context.Context, epoch uint64, attempt *nativeAttempt, identityToken string) {
	if !appleTokenHasEmail(identityToken) {
		m.failDetail(epoch, "apple_email_required", "stage=id_token http=0 code=email_required time="+time.Now().Format(time.RFC3339))
		return
	}
	ctx, cancel := context.WithDeadline(parent, attempt.expires)
	defer cancel()
	var start struct {
		Data struct {
			AttemptID string `json:"attempt_id"`
		} `json:"data"`
	}
	if err := m.nativeRequest(ctx, attempt, "POST", "/v1/auth/oauth/start", "", map[string]string{"provider": "apple"}, &start); err != nil || start.Data.AttemptID == "" {
		m.failNativeRejection(epoch, err, "authorization_failed", "oauth_start")
		return
	}
	attempt.attemptID = start.Data.AttemptID
	var session struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		User         struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	body := map[string]string{"provider": "apple", "id_token": identityToken, "nonce": attempt.verifier}
	if err := m.loginRequest(ctx, "POST", attempt.config.AuthURL+"/auth/v1/token?grant_type=id_token", "", attempt.config.PublishableKey, body, &session); err != nil || session.AccessToken == "" {
		m.failNativeRejection(epoch, err, "authorization_failed", "id_token")
		return
	}
	if strings.TrimSpace(session.User.Email) == "" {
		err := m.nativeRequest(ctx, attempt, "POST", "/v1/auth/session", session.AccessToken, map[string]string{"attempt_id": attempt.attemptID}, nil)
		var rejected loginRejected
		if !errors.As(err, &rejected) || rejected.status != 409 || rejected.message != "apple_email_session_refresh_required" || session.RefreshToken == "" {
			m.failNativeRejection(epoch, err, "apple_session_email_required", "session")
			return
		}
		refresh := map[string]string{"refresh_token": session.RefreshToken}
		session.AccessToken, session.RefreshToken, session.User.Email = "", "", ""
		if err := m.loginRequest(ctx, "POST", attempt.config.AuthURL+"/auth/v1/token?grant_type=refresh_token", "", attempt.config.PublishableKey, refresh, &session); err != nil {
			m.failNativeRejection(epoch, err, "authorization_failed", "session_refresh")
			return
		}
		if session.AccessToken == "" || strings.TrimSpace(session.User.Email) == "" {
			m.failDetail(epoch, "apple_session_email_required", "stage=session_refresh http=422 code=email_required time="+time.Now().Format(time.RFC3339))
			return
		}
	}
	m.registerNative(ctx, epoch, attempt, session.AccessToken)
}

func appleTokenHasEmail(token string) bool {
	parts := strings.Split(token, ".")
	if len(token) > 16384 || len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Email string `json:"email"`
	}
	return json.Unmarshal(payload, &claims) == nil && strings.TrimSpace(claims.Email) != ""
}
