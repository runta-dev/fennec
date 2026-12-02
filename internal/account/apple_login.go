package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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
		AccessToken string `json:"access_token"`
		User        struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	body := map[string]string{"provider": "apple", "id_token": identityToken, "nonce": attempt.verifier}
	if err := m.loginRequest(ctx, "POST", attempt.config.AuthURL+"/auth/v1/token?grant_type=id_token", "", attempt.config.PublishableKey, body, &session); err != nil || session.AccessToken == "" {
		m.failNativeRejection(epoch, err, "authorization_failed", "id_token")
		return
	}
	if strings.TrimSpace(session.User.Email) == "" {
		cleanup, stop := context.WithTimeout(ctx, 3*time.Second)
		_ = m.loginRequest(cleanup, "POST", attempt.config.AuthURL+"/auth/v1/logout?scope=local", session.AccessToken, attempt.config.PublishableKey, nil, nil)
		stop()
		m.appleBrowserFallback(parent, epoch, attempt)
		return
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

func (m *Manager) appleBrowserFallback(ctx context.Context, epoch uint64, previous *nativeAttempt) {
	verifier := make([]byte, 32)
	if _, err := rand.Read(verifier); err != nil {
		m.failNativeRejection(epoch, err, "authorization_failed", "oauth_start")
		return
	}
	attempt := &nativeAttempt{config: previous.config, provider: "apple", verifier: base64.RawURLEncoding.EncodeToString(verifier), expires: previous.expires}
	m.mu.Lock()
	if m.state.Epoch != epoch || m.native != previous || ctx.Err() != nil || m.state.Status != "authorizing" {
		m.mu.Unlock()
		return
	}
	m.native = attempt
	m.mu.Unlock()
	m.startNative(ctx, epoch, attempt, "apple")
}
