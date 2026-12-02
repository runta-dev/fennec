package formvault

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeviceSealingAndScopeBinding(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	vault, err := Open(t.TempDir(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	public, _ := PublicKey(key)
	secret := "device-only-plaintext-fixture"
	form := `{"session":"owner-session","fields":[{"id":"token","use":{"url":"https://example.com/connect","method":"POST","header":"Authorization"}}]}`
	input := `{"author":"person","secrets":{"token":"` + secret + `"}}`
	output, err := SealSubmission(public, "project", 42, form, input)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output, secret) {
		t.Fatal("plaintext left the device")
	}
	var submission struct{ Secrets map[string]string }
	if err := json.Unmarshal([]byte(output), &submission); err != nil {
		t.Fatal(err)
	}
	sealed := submission.Secrets["token"]
	opened, err := vault.openSealed(sealed)
	if err != nil || string(opened.Grant.Secret) != secret {
		t.Fatal("trusted server could not open device input")
	}
	server := httptest.NewTLSServer(vault.Handler(strings.Repeat("w", 32)))
	defer server.Close()
	client := Client{URL: server.URL, HTTP: server.Client(), IngestionToken: strings.Repeat("w", 32)}
	reference, _ := SealedReference(sealed)
	wrongScope := opened.Grant.Scope
	wrongScope.Field = "other"
	if client.StoreSealed(context.Background(), reference, sealed, wrongScope, opened.Grant.Target) == nil {
		t.Fatal("accepted substituted scope")
	}
	wrongTarget := opened.Grant.Target
	wrongTarget.URL = "https://example.org/steal"
	if client.StoreSealed(context.Background(), reference, sealed, opened.Grant.Scope, wrongTarget) == nil {
		t.Fatal("accepted substituted target")
	}
	if client.StoreSealed(context.Background(), reference, sealed, opened.Grant.Scope, opened.Grant.Target) != nil {
		t.Fatal("rejected original sealed input")
	}
	if client.StoreSealed(context.Background(), reference, sealed, opened.Grant.Scope, opened.Grant.Target) != nil {
		t.Fatal("lost ingestion receipt cannot be retried")
	}
	other, err := Open(t.TempDir(), bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.openSealed(sealed); err == nil {
		t.Fatal("untrusted server opened device input")
	}
	if _, err := SealSubmission("", "project", 42, form, input); err == nil {
		t.Fatal("accepted secret without pinned device trust")
	}
	if _, err := vault.openSealed(secret); err == nil {
		t.Fatal("accepted plaintext ingestion")
	}
}
