package board

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"fennec/internal/formvault"
)

func TestFormStoresSecretInRemoteEncryptedVault(t *testing.T) {
	vault, err := formvault.Open(t.TempDir(), bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	server := httptest.NewTLSServer(vault.Handler(strings.Repeat("w", 32)))
	defer server.Close()
	store := testStore(t)
	store.FormSecrets = remoteFormSecrets{client: formvault.Client{URL: server.URL, IngestionToken: strings.Repeat("w", 32), HTTP: server.Client()}}
	project, err := store.CreateProject(Project{Name: "Forms"})
	if err != nil {
		t.Fatal(err)
	}
	definition := MessageForm{Kind: "form", Fields: []FormField{{ID: "token", Label: "Token", Kind: "password", Required: true}}}
	if _, err := store.PostForm(project.ID, "Connect account", definition); err == nil {
		t.Fatal("accepted secret without fixed use target")
	}
	definition.Fields[0].Use = &formvault.Target{URL: "https://example.invalid/operation", Method: "POST", Header: "Authorization", Prefix: "Bearer "}
	message, err := store.PostForm(project.ID, "Connect account", definition)
	if err != nil {
		t.Fatal(err)
	}
	secret := "remote-vault-form-fixture"
	publicKey, _ := formvault.PublicKey(bytes.Repeat([]byte{5}, 32))
	sealed, err := formvault.Seal(publicKey, formvault.Grant{Scope: formvault.Scope{Project: project.ID, Message: message.ID, Field: "token"}, Target: *definition.Fields[0].Use, Secret: []byte(secret)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Secrets: map[string]string{"token": secret}}); err == nil {
		t.Fatal("accepted unsealed secret")
	}
	out, err := store.SubmitForm(project.ID, message.ID, FormSubmission{Author: "person", Secrets: map[string]string{"token": sealed}})
	if err != nil {
		t.Fatal(err)
	}
	reference := out.Form.Response.Values["token"].SecretRef
	if !strings.HasPrefix(reference, "secret:") {
		t.Fatal("missing restricted reference")
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(channel)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(secret)) {
		t.Fatal("plaintext in channel or wake")
	}
	if _, err := store.UseFormSecret(project.ID, message.ID, "token", reference, 1, "wrong-session"); err == nil {
		t.Fatal("wrong recipient could use reference")
	}
	if _, err := store.UseFormSecret(project.ID, message.ID, "another-field", reference, 0, ""); err == nil {
		t.Fatal("wrong field could use reference")
	}
}
