package board

import (
	"context"
	"fennec/internal/formvault"
	"fmt"
	"os"
	"strings"
)

type FormSecretStore interface {
	StoreFormSecret(project string, message int, field, reference string, plaintext []byte) error
}

type BoundFormSecretStore interface {
	StoreBoundFormSecret(scope formvault.Scope, target formvault.Target, reference string, plaintext []byte) error
	UseFormSecret(scope formvault.Scope, reference string) (int, error)
}

type remoteFormSecrets struct{ client formvault.Client }

func (remote remoteFormSecrets) StoreFormSecret(project string, message int, field, reference string, plaintext []byte) error {
	return ErrInvalid
}
func (remote remoteFormSecrets) StoreBoundFormSecret(scope formvault.Scope, target formvault.Target, reference string, plaintext []byte) error {
	return remote.client.StoreSealed(context.Background(), reference, string(plaintext), scope, target)
}
func (remote remoteFormSecrets) UseFormSecret(scope formvault.Scope, reference string) (int, error) {
	return remote.client.Use(context.Background(), reference, scope)
}

func ConfiguredFormSecrets() FormSecretStore {
	endpoint := os.Getenv("FENNEC_FORM_VAULT_URL")
	token := os.Getenv("FENNEC_FORM_VAULT_INGESTION_TOKEN")
	if formvault.ClientPublicKey == "" || !strings.HasPrefix(endpoint, "https://") || len(token) < 32 {
		return nil
	}
	return remoteFormSecrets{client: formvault.Client{URL: endpoint, IngestionToken: token}}
}

func (s Store) storeFormSecret(project string, message int, form MessageForm, field string, plaintext []byte) (string, error) {
	defer clear(plaintext)
	if s.FormSecrets == nil {
		return "", fmt.Errorf("%w: secure input is unavailable", ErrInvalid)
	}
	reference, err := formvault.SealedReference(string(plaintext))
	if err != nil {
		return "", ErrInvalid
	}
	if provider, ok := s.FormSecrets.(BoundFormSecretStore); ok {
		var target *formvault.Target
		for _, definition := range form.Fields {
			if definition.ID == field {
				target = definition.Use
			}
		}
		if target == nil {
			return "", ErrInvalid
		}
		err = provider.StoreBoundFormSecret(formvault.Scope{Project: project, Message: message, Session: form.Session, Field: field}, *target, reference, plaintext)
	} else {
		err = s.FormSecrets.StoreFormSecret(project, message, field, reference, plaintext)
	}
	if err != nil {
		return "", fmt.Errorf("secure input could not be saved")
	}
	return reference, nil
}

func (s Store) UseFormSecret(project string, message int, field, reference string, number int, session string) (int, error) {
	provider, ok := s.FormSecrets.(BoundFormSecretStore)
	if !ok {
		return 0, ErrInvalid
	}
	channel, err := s.Main(project)
	if err != nil {
		return 0, err
	}
	for _, item := range channel.Messages {
		if item.ID != message || item.Form == nil {
			continue
		}
		form := item.Form
		if form.State != "submitted" || form.Response == nil || form.Number != number || form.Session != session || reference == "" || form.Response.Values[field].SecretRef != reference {
			return 0, ErrConflict
		}
		if number != 0 {
			request, err := s.Request(project, number)
			if err != nil {
				return 0, err
			}
			if request.Session != session || request.Status == Resolved {
				return 0, ErrConflict
			}
		}
		status, err := provider.UseFormSecret(formvault.Scope{Project: project, Message: message, Session: session, Field: field}, reference)
		if err != nil {
			return 0, fmt.Errorf("secure operation unavailable or already used")
		}
		return status, nil
	}
	return 0, ErrNotFound
}
