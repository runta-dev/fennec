package account

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

func AppleTokenDiagnostics(token, expectedNonce string) string {
	if len(token) > 16384 {
		return "jwt_parse=invalid"
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "jwt_parse=invalid"
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "jwt_parse=invalid"
	}
	var claims struct {
		Email        *string         `json:"email"`
		PrivateEmail json.RawMessage `json:"is_private_email"`
		Audience     json.RawMessage `json:"aud"`
		Issuer       string          `json:"iss"`
		Nonce        string          `json:"nonce"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return "jwt_parse=invalid"
	}
	email := "absent"
	if claims.Email != nil {
		email = "empty"
		if strings.TrimSpace(*claims.Email) != "" {
			email = "present"
		}
	}
	privateEmail := "absent"
	if len(claims.PrivateEmail) > 0 {
		privateEmail = "unknown"
		switch string(claims.PrivateEmail) {
		case "true", `"true"`:
			privateEmail = "true"
		case "false", `"false"`:
			privateEmail = "false"
		}
	}
	var audience string
	var audiences []string
	if json.Unmarshal(claims.Audience, &audience) == nil {
		audiences = []string{audience}
	} else {
		_ = json.Unmarshal(claims.Audience, &audiences)
	}
	audienceMatches := false
	for _, audience := range audiences {
		if audience == "com.runta.fennec.ios" {
			audienceMatches = true
		}
	}
	return fmt.Sprintf("jwt_parse=ok jwt_email=%s jwt_private_email=%s jwt_audience_matches=%t jwt_issuer_matches=%t jwt_nonce_matches=%t", email, privateEmail, audienceMatches, claims.Issuer == "https://appleid.apple.com", expectedNonce != "" && claims.Nonce == expectedNonce)
}
