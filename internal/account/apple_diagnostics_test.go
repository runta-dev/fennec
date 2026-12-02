package account

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestAppleTokenDiagnosticsOnlyReportAllowlistedFacts(t *testing.T) {
	for _, test := range []struct {
		name, payload, email, private string
	}{
		{"email", `{"email":"private-person@example.com","is_private_email":false,"aud":"com.runta.fennec.ios","iss":"https://appleid.apple.com","nonce":"private-nonce","sub":"private-sub"}`, "present", "false"},
		{"relay", `{"email":"private-person@privaterelay.appleid.com","is_private_email":"true","aud":["com.runta.fennec.ios"],"iss":"https://appleid.apple.com","nonce":"private-nonce"}`, "present", "true"},
		{"missing", `{"aud":"com.runta.fennec.ios","iss":"https://appleid.apple.com","nonce":"private-nonce"}`, "absent", "absent"},
		{"empty", `{"email":"","is_private_email":"private-value","aud":"com.runta.fennec.ios","iss":"https://appleid.apple.com","nonce":"private-nonce"}`, "empty", "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			token := "header." + base64.RawURLEncoding.EncodeToString([]byte(test.payload)) + ".private-signature"
			detail := AppleTokenDiagnostics(token, "private-nonce")
			for _, expected := range []string{"jwt_parse=ok", "jwt_email=" + test.email, "jwt_private_email=" + test.private, "jwt_audience_matches=true", "jwt_issuer_matches=true", "jwt_nonce_matches=true"} {
				if !strings.Contains(detail, expected) {
					t.Errorf("missing %s: %s", expected, detail)
				}
			}
			if strings.Contains(detail, "private-") || strings.Contains(detail, "@") || strings.Contains(detail, token) {
				t.Fatal("provider data escaped diagnostics")
			}
		})
	}
}

func TestAppleTokenDiagnosticsRejectMalformedAndMismatchedClaims(t *testing.T) {
	for _, token := range []string{"", "private-token", "header.???.signature", "header." + base64.RawURLEncoding.EncodeToString([]byte(`{"email":123}`)) + ".sig", strings.Repeat("x", 16385)} {
		if AppleTokenDiagnostics(token, "nonce") != "jwt_parse=invalid" {
			t.Fatal("malformed diagnostic payload accepted")
		}
	}
	token := "header." + base64.RawURLEncoding.EncodeToString([]byte(`{"aud":"private-audience","iss":"private-issuer","nonce":"private-nonce"}`)) + ".sig"
	detail := AppleTokenDiagnostics(token, "different-nonce")
	for _, expected := range []string{"jwt_audience_matches=false", "jwt_issuer_matches=false", "jwt_nonce_matches=false"} {
		if !strings.Contains(detail, expected) {
			t.Fatalf("missing mismatch: %s", detail)
		}
	}
}
