package formvault

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/nacl/box"
)

const ClientPublicKey = ""

type SealedGrant struct {
	Reference string `json:"reference"`
	Grant     Grant  `json:"grant"`
}

func sealingKeys(key []byte) ([32]byte, [32]byte) {
	material := append([]byte("fennec-form-sealing-v1\x00"), key...)
	private := sha256.Sum256(material)
	clear(material)
	encoded, _ := curve25519.X25519(private[:], curve25519.Basepoint)
	var public [32]byte
	copy(public[:], encoded)
	return public, private
}

func PublicKey(key []byte) (string, error) {
	if len(key) != 32 {
		return "", ErrInvalid
	}
	public, private := sealingKeys(key)
	clear(private[:])
	return hex.EncodeToString(public[:]), nil
}

func Seal(publicKey string, grant Grant) (string, error) {
	encoded, err := hex.DecodeString(publicKey)
	if err != nil || len(encoded) != 32 || grant.Target.Validate() != nil || len(grant.Secret) == 0 || len(grant.Secret) > 16384 {
		return "", ErrUnavailable
	}
	var public [32]byte
	copy(public[:], encoded)
	identifier := make([]byte, 16)
	if _, err := rand.Read(identifier); err != nil {
		return "", ErrUnavailable
	}
	reference := "secret:" + hex.EncodeToString(identifier)
	plaintext, err := json.Marshal(SealedGrant{Reference: reference, Grant: grant})
	if err != nil {
		return "", ErrInvalid
	}
	defer clear(plaintext)
	ciphertext, err := box.SealAnonymous(nil, plaintext, &public, rand.Reader)
	if err != nil {
		return "", ErrUnavailable
	}
	return reference + ":" + base64.RawStdEncoding.EncodeToString(ciphertext), nil
}

func SealedReference(sealed string) (string, error) {
	parts := strings.SplitN(sealed, ":", 3)
	if len(parts) != 3 {
		return "", ErrInvalid
	}
	reference := parts[0] + ":" + parts[1]
	if _, err := referenceID(reference); err != nil {
		return "", ErrInvalid
	}
	ciphertext, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(ciphertext) < box.AnonymousOverhead || len(ciphertext) > 48<<10 {
		return "", ErrInvalid
	}
	return reference, nil
}

func (vault *Vault) openSealed(sealed string) (SealedGrant, error) {
	reference, err := SealedReference(sealed)
	if err != nil {
		return SealedGrant{}, ErrInvalid
	}
	ciphertext, _ := base64.RawStdEncoding.DecodeString(strings.SplitN(sealed, ":", 3)[2])
	plaintext, ok := box.OpenAnonymous(nil, ciphertext, &vault.sealPublic, &vault.sealPrivate)
	if !ok {
		return SealedGrant{}, ErrInvalid
	}
	defer clear(plaintext)
	var input SealedGrant
	if json.Unmarshal(plaintext, &input) != nil || input.Reference != reference {
		clear(input.Grant.Secret)
		return SealedGrant{}, ErrInvalid
	}
	return input, nil
}

func SealSubmission(publicKey, project string, message int, formJSON, submissionJSON string) (string, error) {
	var form struct {
		Session string `json:"session"`
		Fields  []struct {
			ID  string  `json:"id"`
			Use *Target `json:"use"`
		} `json:"fields"`
	}
	var submission map[string]json.RawMessage
	if json.Unmarshal([]byte(formJSON), &form) != nil || json.Unmarshal([]byte(submissionJSON), &submission) != nil {
		return "", ErrInvalid
	}
	var secrets map[string]string
	if raw := submission["secrets"]; len(raw) != 0 && json.Unmarshal(raw, &secrets) != nil {
		return "", ErrInvalid
	}
	defer clear(secrets)
	sealed := map[string]string{}
	for field, secret := range secrets {
		if secret == "" {
			continue
		}
		var target *Target
		for _, definition := range form.Fields {
			if definition.ID == field {
				target = definition.Use
			}
		}
		if target == nil {
			return "", ErrInvalid
		}
		plaintext := []byte(secret)
		value, err := Seal(publicKey, Grant{Scope: Scope{Project: project, Message: message, Session: form.Session, Field: field}, Target: *target, Secret: plaintext})
		clear(plaintext)
		if err != nil {
			return "", err
		}
		sealed[field] = value
	}
	submission["secrets"], _ = json.Marshal(sealed)
	result, err := json.Marshal(submission)
	return string(result), err
}
