package account

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	return m.native != nil && m.native.provider == "apple" && m.state.Status == "authorizing" &&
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
	ctx, cancel := context.WithDeadline(parent, attempt.expires)
	defer cancel()
	var start struct {
		Data struct {
			AttemptID string `json:"attempt_id"`
		} `json:"data"`
	}
	if err := m.nativeRequest(ctx, attempt, "POST", "/v1/auth/oauth/start", "", map[string]string{"provider": "apple"}, &start); err != nil || start.Data.AttemptID == "" {
		m.fail(epoch, "authorization_failed")
		return
	}
	attempt.attemptID = start.Data.AttemptID
	var session struct {
		AccessToken string `json:"access_token"`
	}
	body := map[string]string{"provider": "apple", "id_token": identityToken, "nonce": attempt.verifier}
	if err := m.loginRequest(ctx, "POST", attempt.config.AuthURL+"/auth/v1/token?grant_type=id_token", "", attempt.config.PublishableKey, body, &session); err != nil || session.AccessToken == "" {
		m.fail(epoch, "authorization_failed")
		return
	}
	m.registerNative(ctx, epoch, attempt, session.AccessToken)
}
