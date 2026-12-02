package board

import "fmt"

type FormSecretStore interface {
	StoreFormSecret(project string, message int, field, reference string, plaintext []byte) error
}

func (s Store) storeFormSecret(project string, message int, field string, plaintext []byte) (string, error) {
	defer clear(plaintext)
	if s.FormSecrets == nil {
		return "", fmt.Errorf("%w: secure input is unavailable", ErrInvalid)
	}
	reference := "secret:" + randomID()
	if err := s.FormSecrets.StoreFormSecret(project, message, field, reference, plaintext); err != nil {
		return "", fmt.Errorf("secure input could not be saved")
	}
	return reference, nil
}
