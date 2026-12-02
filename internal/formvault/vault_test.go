package formvault

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testReference = "secret:0123456789abcdef0123456789abcdef"

func TestEncryptedOneTimeUseSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	key := bytes.Repeat([]byte{7}, 32)
	secret := "form-vault-sensitive-fixture"
	var calls atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if request.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("missing injected secret")
		}
		writer.Write([]byte(secret))
	}))
	defer target.Close()
	vault, err := Open(directory, key)
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{Project: "one", Message: 1, Field: "token", Session: "run-one"}
	grant := Grant{Scope: scope, Target: Target{URL: target.URL, Method: "POST", Header: "Authorization", Prefix: "Bearer "}, Secret: []byte(secret)}
	if err := vault.Store(ctx, testReference, grant); err != nil {
		t.Fatal(err)
	}
	if err := vault.Close(); err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if bytes.Contains(data, []byte(secret)) || bytes.Contains(data, key) {
			t.Error("plaintext or encryption key persisted with grants")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	vault, err = Open(directory, key)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	vault.client = target.Client()
	wrong := scope
	wrong.Session = "another-run"
	if _, err := vault.Use(ctx, testReference, wrong); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted wrong scope")
	}
	var group sync.WaitGroup
	var successes atomic.Int32
	for range 8 {
		group.Go(func() {
			status, err := vault.Use(ctx, testReference, scope)
			if err == nil && status == 200 {
				successes.Add(1)
			}
		})
	}
	group.Wait()
	if calls.Load() != 1 || successes.Load() != 1 {
		t.Fatalf("calls=%d successful uses=%d", calls.Load(), successes.Load())
	}
	if err := vault.Store(ctx, testReference, Grant{Scope: scope, Target: grant.Target, Secret: []byte(secret)}); err == nil {
		t.Fatal("recreated a consumed reference")
	}
}

func TestVaultHTTPNeverReturnsSecretOrEcho(t *testing.T) {
	vault, err := Open(t.TempDir(), bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	secret := "fixture-never-return-this"
	target := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Echo", secret)
		writer.Write([]byte(secret))
	}))
	defer target.Close()
	vault.client = target.Client()
	server := httptest.NewTLSServer(vault.Handler(strings.Repeat("a", 32)))
	defer server.Close()
	client := Client{URL: server.URL, HTTP: server.Client(), IngestionToken: strings.Repeat("a", 32)}
	scope := Scope{Project: "one", Message: 1, Field: "token"}
	grant := Grant{Scope: scope, Target: Target{URL: target.URL, Method: "GET", Header: "Authorization"}, Secret: []byte(secret)}
	publicKey, _ := PublicKey(bytes.Repeat([]byte{9}, 32))
	sealed, err := Seal(publicKey, grant)
	if err != nil {
		t.Fatal(err)
	}
	reference, _ := SealedReference(sealed)
	wrong := client
	wrong.IngestionToken = strings.Repeat("b", 32)
	if err := wrong.StoreSealed(context.Background(), reference, sealed, scope, grant.Target); err == nil {
		t.Fatal("accepted invalid ingestion token")
	}
	if err := client.StoreSealed(context.Background(), reference, sealed, scope, grant.Target); err != nil {
		t.Fatal(err)
	}
	status, err := client.Use(context.Background(), reference, scope)
	if err != nil || status != 200 {
		t.Fatalf("use status=%d error=%v", status, err)
	}
	if _, err := client.Use(context.Background(), reference, scope); err == nil {
		t.Fatal("reused reference")
	}
}

func TestExpiredAndFailedUseCannotBeReplayed(t *testing.T) {
	vault, err := Open(t.TempDir(), bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	ctx := context.Background()
	scope := Scope{Project: "one", Message: 1, Field: "token"}
	grant := Grant{Scope: scope, Target: Target{URL: "https://127.0.0.1/", Method: "GET", Header: "Authorization"}, Secret: []byte("fixture")}
	if err := vault.Store(ctx, testReference, grant); err != nil {
		t.Fatal(err)
	}
	if _, err := vault.Use(ctx, testReference, scope); err == nil {
		t.Fatal("contacted private destination")
	}
	if _, err := vault.Use(ctx, testReference, scope); !errors.Is(err, ErrConsumed) {
		t.Fatal("failed operation did not consume reference")
	}
	second := "secret:11111111111111111111111111111111"
	grant.Secret = []byte("fixture")
	if err := vault.Store(ctx, second, grant); err != nil {
		t.Fatal(err)
	}
	vault.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if err := vault.PurgeExpired(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := vault.Use(ctx, second, scope); !errors.Is(err, ErrConsumed) {
		t.Fatal("expired reference accepted")
	}
}

func TestPrivateDestinationsBlocked(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "::1", "fd00::1", "64:ff9b::a00:1"} {
		if publicAddress(netip.MustParseAddr(address)) {
			t.Errorf("allowed %s", address)
		}
	}
	for _, target := range []Target{{URL: "http://example.com", Method: "GET", Header: "Authorization"}, {URL: "https://user:pass@example.com", Method: "GET", Header: "Authorization"}, {URL: "https://example.com", Method: "CONNECT", Header: "Authorization"}, {URL: "https://example.com", Method: "GET", Header: "Host"}, {URL: "https://example.com", Method: "GET", Header: "Authorization", Prefix: "\r\nInjected: yes"}} {
		if target.Validate() == nil {
			t.Fatal("accepted unsafe operation")
		}
	}
}
