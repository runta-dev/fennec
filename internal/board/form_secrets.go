package board

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func (s Store) storeFormSecret(project string, message int, field string, plaintext []byte) (string, error) {
	defer clear(plaintext)
	directory := filepath.Join(s.Home, ".config", "fennec", "form-secrets")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", fmt.Errorf("secret storage unavailable")
	}
	keyPath := filepath.Join(directory, "key")
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", fmt.Errorf("secret storage unavailable")
	}
	file, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err == nil {
		_, err = file.Write(key)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			return "", fmt.Errorf("secret storage unavailable")
		}
	} else {
		file, err = os.OpenFile(keyPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return "", fmt.Errorf("secret storage unavailable")
		}
		_, err = io.ReadFull(file, key)
		file.Close()
		if err != nil || len(key) != 32 {
			return "", fmt.Errorf("secret storage unavailable")
		}
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("secret storage unavailable")
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return "", fmt.Errorf("secret storage unavailable")
	}
	identifier := make([]byte, 24)
	if _, err := rand.Read(identifier); err != nil {
		return "", fmt.Errorf("secret storage unavailable")
	}
	reference := "secret:" + hex.EncodeToString(identifier)
	binding := fmt.Sprintf("%s/%d/%s/%s", project, message, field, reference)
	sealed := aead.Seal(nil, nil, plaintext, []byte(binding))
	if err := os.WriteFile(filepath.Join(directory, hex.EncodeToString(identifier)), sealed, 0600); err != nil {
		return "", fmt.Errorf("secret storage unavailable")
	}
	return reference, nil
}
