package formvault

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Scope struct {
	Project string `json:"project"`
	Session string `json:"session"`
	Message int    `json:"message"`
	Field   string `json:"field"`
}

type Target struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Header    string            `json:"header,omitempty"`
	Prefix    string            `json:"prefix,omitempty"`
	JSONField string            `json:"json_field,omitempty"`
	Body      map[string]string `json:"body,omitempty"`
}

func (target Target) Validate() error {
	parsed, err := url.Parse(target.URL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || len(target.URL) > 2048 {
		return ErrInvalid
	}
	if target.Method != "GET" && target.Method != "POST" && target.Method != "PUT" && target.Method != "PATCH" && target.Method != "DELETE" {
		return ErrInvalid
	}
	if (target.Header == "") == (target.JSONField == "") || strings.ContainsAny(target.Prefix, "\r\n") || len(target.Prefix) > 80 {
		return ErrInvalid
	}
	if target.Header != "" {
		if !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,79}$`).MatchString(target.Header) {
			return ErrInvalid
		}
		switch http.CanonicalHeaderKey(target.Header) {
		case "Host", "Content-Length", "Transfer-Encoding", "Connection", "Proxy-Authorization", "Trailer", "Upgrade":
			return ErrInvalid
		}
	}
	if target.JSONField != "" && (!regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,79}$`).MatchString(target.JSONField) || target.Method == "GET" || target.Prefix != "") {
		return ErrInvalid
	}
	encoded, _ := json.Marshal(target.Body)
	if len(encoded) > 8192 {
		return ErrInvalid
	}
	return nil
}

type Grant struct {
	Scope   Scope     `json:"scope"`
	Target  Target    `json:"target"`
	Secret  []byte    `json:"secret"`
	Expires time.Time `json:"expires"`
}

var (
	ErrInvalid     = errors.New("invalid secure operation")
	ErrUnavailable = errors.New("secure operation unavailable")
	ErrConsumed    = errors.New("secure reference expired or already used")
)

type Vault struct {
	sealPublic  [32]byte
	sealPrivate [32]byte
	database    *sql.DB
	cipher      cipher.AEAD
	client      *http.Client
	now         func() time.Time
}

func Open(directory string, key []byte) (*Vault, error) {
	if len(key) != 32 {
		return nil, ErrInvalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrUnavailable
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrUnavailable
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, ErrUnavailable
	}
	path := filepath.Join(directory, "grants.sqlite")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, ErrUnavailable
	}
	file.Close()
	database, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, ErrUnavailable
	}
	database.SetMaxOpenConns(1)
	if _, err := database.Exec(`PRAGMA busy_timeout=5000; PRAGMA synchronous=FULL; CREATE TABLE IF NOT EXISTS grants (id TEXT PRIMARY KEY, encrypted BLOB, consumed INTEGER NOT NULL DEFAULT 0, expires INTEGER NOT NULL); CREATE INDEX IF NOT EXISTS grant_expiry ON grants(expires) WHERE consumed = 0;`); err != nil {
		database.Close()
		return nil, ErrUnavailable
	}
	public, private := sealingKeys(key)
	return &Vault{database: database, cipher: aead, client: restrictedClient(), now: time.Now, sealPublic: public, sealPrivate: private}, nil
}

func (vault *Vault) Close() error { return vault.database.Close() }

func referenceID(reference string) (string, error) {
	if !regexp.MustCompile(`^secret:[a-f0-9]{32,64}$`).MatchString(reference) {
		return "", ErrInvalid
	}
	digest := sha256.Sum256([]byte(reference))
	return hex.EncodeToString(digest[:]), nil
}

func (vault *Vault) Store(ctx context.Context, reference string, grant Grant) error {
	defer clear(grant.Secret)
	id, err := referenceID(reference)
	if err != nil || grant.Scope.Project == "" || grant.Scope.Message < 1 || grant.Scope.Field == "" || len(grant.Secret) == 0 || len(grant.Secret) > 16384 || grant.Target.Validate() != nil {
		return ErrInvalid
	}
	grant.Expires = vault.now().Add(time.Hour)
	plaintext, err := json.Marshal(grant)
	if err != nil {
		return ErrInvalid
	}
	defer clear(plaintext)
	nonce := make([]byte, vault.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return ErrUnavailable
	}
	encrypted := vault.cipher.Seal(nonce, nonce, plaintext, []byte(id))
	if _, err := vault.database.ExecContext(ctx, "INSERT INTO grants(id, encrypted, expires) VALUES (?, ?, ?)", id, encrypted, grant.Expires.Unix()); err != nil {
		var existing []byte
		if vault.database.QueryRowContext(ctx, "SELECT encrypted FROM grants WHERE id = ? AND consumed = 0 AND expires > ?", id, vault.now().Unix()).Scan(&existing) != nil || len(existing) < vault.cipher.NonceSize() {
			return ErrUnavailable
		}
		nonceSize := vault.cipher.NonceSize()
		decoded, err := vault.cipher.Open(nil, existing[:nonceSize], existing[nonceSize:], []byte(id))
		if err != nil {
			return ErrUnavailable
		}
		defer clear(decoded)
		var previous Grant
		if json.Unmarshal(decoded, &previous) != nil {
			return ErrUnavailable
		}
		defer clear(previous.Secret)
		grant.Expires = previous.Expires
		candidate, err := json.Marshal(grant)
		defer clear(candidate)
		if err != nil || !bytes.Equal(candidate, decoded) {
			return ErrUnavailable
		}
	}
	return nil
}

func (vault *Vault) PurgeExpired(ctx context.Context) error {
	_, err := vault.database.ExecContext(ctx, "UPDATE grants SET encrypted = NULL, consumed = 1 WHERE consumed = 0 AND expires <= ?", vault.now().Unix())
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

func (vault *Vault) take(ctx context.Context, reference string, scope Scope) (Grant, error) {
	id, err := referenceID(reference)
	if err != nil {
		return Grant{}, err
	}
	transaction, err := vault.database.BeginTx(ctx, nil)
	if err != nil {
		return Grant{}, ErrUnavailable
	}
	defer transaction.Rollback()
	var encrypted []byte
	if err := transaction.QueryRowContext(ctx, "SELECT encrypted FROM grants WHERE id = ? AND consumed = 0", id).Scan(&encrypted); err != nil {
		return Grant{}, ErrConsumed
	}
	nonceSize := vault.cipher.NonceSize()
	if len(encrypted) < nonceSize {
		return Grant{}, ErrUnavailable
	}
	plaintext, err := vault.cipher.Open(nil, encrypted[:nonceSize], encrypted[nonceSize:], []byte(id))
	if err != nil {
		return Grant{}, ErrUnavailable
	}
	defer clear(plaintext)
	var grant Grant
	if json.Unmarshal(plaintext, &grant) != nil {
		return Grant{}, ErrUnavailable
	}
	if grant.Scope != scope {
		clear(grant.Secret)
		return Grant{}, ErrInvalid
	}
	if _, err := transaction.ExecContext(ctx, "UPDATE grants SET encrypted = NULL, consumed = 1 WHERE id = ?", id); err != nil {
		clear(grant.Secret)
		return Grant{}, ErrUnavailable
	}
	if err := transaction.Commit(); err != nil {
		clear(grant.Secret)
		return Grant{}, ErrUnavailable
	}
	if !vault.now().Before(grant.Expires) {
		clear(grant.Secret)
		return Grant{}, ErrConsumed
	}
	return grant, nil
}
