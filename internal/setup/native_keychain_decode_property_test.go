package setup

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A JSON Keychain credential decodes to the same JSON whether the agent stored
// it raw, hex-encoded, or in go-keyring's base64 form.
func TestPropertyNativeKeychainDecodesEveryStoredForm(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		credential := map[string]any{"token": proptest.Text(r, 40), "email": proptest.Multibyte(r), "project_id": proptest.Word(r, 10), "expiry": r.Int63()}
		raw, _ := json.Marshal(credential)
		form := proptest.Pick(r, "json", "hex", "go-keyring")
		stored := raw
		switch form {
		case "hex":
			stored = []byte(hex.EncodeToString(raw))
		case "go-keyring":
			stored = []byte("go-keyring-base64:" + base64.StdEncoding.EncodeToString(raw))
		}
		pad := func() string { return proptest.Pick(r, "", " ", "\n", "\t ", "\r\n") }
		stored = append(append([]byte(pad()), stored...), pad()...)
		service := proptest.Pick(r, "antigravity", "Claude Code-credentials", "kimi-"+proptest.Word(r, 6), "codex")
		decoded, err := decodeNativeKeychain(service, stored)
		if err != nil {
			t.Fatalf("%s value %q for %s: %v", form, stored, service, err)
		}
		if !bytes.Equal(decoded, raw) {
			t.Fatalf("%s value decoded to %q, want %q", form, decoded, raw)
		}
	})
}
