package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestModelIdentityReconcilePreservesExistingLogin(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".codex"), 0700)
	auth := filepath.Join(home, ".codex/auth.json")
	os.WriteFile(auth, []byte(`{"existing":true}`), 0600)
	if err := restoreLocalCodexIdentity(context.Background(), home, func(context.Context, ...string) ([]byte, error) {
		t.Fatal("existing identity switched")
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(auth)
	if string(data) != `{"existing":true}` {
		t.Fatal("overwrote existing identity")
	}
}

func TestIdentityRestoreSelectsOnlyOneEligibleAccount(t *testing.T) {
	for _, mode := range []string{"single", "ambiguous", "hidden", "disabled", "local-home", "access-only", "missing-output"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			entry := map[string]any{"agent": "codex", "on": true, "user": "fixture-user", "auth": map[string]string{"token": "fixture"}}
			switch mode {
			case "hidden":
				entry["hidden"] = true
			case "disabled":
				entry["on"] = false
			case "local-home":
				entry["home"] = "/local-only"
			case "access-only":
				entry["accessOnly"] = true
			}
			entries := []map[string]any{entry}
			if mode == "ambiguous" {
				entries = append(entries, map[string]any{"agent": "codex", "on": true, "user": "second-user", "auth": "fixture"})
			}
			root := filepath.Join(home, ".config/magpie")
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(entries)
			if err := os.WriteFile(filepath.Join(root, "logins.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			err := restoreLocalCodexIdentity(context.Background(), home, func(_ context.Context, args ...string) ([]byte, error) {
				calls++
				if !reflect.DeepEqual(args, []string{"accounts", "switch", "codex", "fixture-user"}) {
					t.Fatal(args)
				}
				if mode == "missing-output" {
					return nil, nil
				}
				if err := os.MkdirAll(filepath.Join(home, ".codex"), 0700); err != nil {
					return nil, err
				}
				return nil, os.WriteFile(filepath.Join(home, ".codex/auth.json"), []byte(`{"restored":true}`), 0600)
			})
			if (err != nil) != (mode == "missing-output") {
				t.Fatalf("unexpected restore result: %v", err)
			}
			want := 0
			if mode == "single" || mode == "missing-output" {
				want = 1
			}
			if calls != want {
				t.Fatalf("unexpected identity switching: %d", calls)
			}
		})
	}
}

// FEN-502: the Mac's only switched-on Codex account was kept access token
// only. Restoration picked it, magpie refused the switch, and every
// preparation ended in "model account restoration failed" with no reason.
func TestIdentityRestoreSkipsAccessOnlyBesideSwitchableAccount(t *testing.T) {
	home := t.TempDir()
	writeIdentityLogins(t, home, []map[string]any{
		{"agent": "codex", "on": true, "user": "kept@example.com", "auth": map[string]string{"token": "fixture"}, "accessOnly": true},
		{"agent": "codex", "on": true, "user": "signed@example.com", "auth": map[string]string{"token": "fixture"}},
	})
	var switched []string
	err := restoreLocalCodexIdentity(context.Background(), home, func(_ context.Context, args ...string) ([]byte, error) {
		switched = args
		os.MkdirAll(filepath.Join(home, ".codex"), 0700)
		return nil, os.WriteFile(filepath.Join(home, ".codex/auth.json"), []byte(`{}`), 0600)
	})
	if err != nil || !reflect.DeepEqual(switched, []string{"accounts", "switch", "codex", "signed@example.com"}) {
		t.Fatalf("restore = %v, switched %v", err, switched)
	}
}

func TestIdentityRestoreFailureSaysWhyWithoutAccountOrSecret(t *testing.T) {
	home := t.TempDir()
	writeIdentityLogins(t, home, []map[string]any{{"agent": "codex", "on": true, "user": "me@example.com", "auth": map[string]string{"token": "fixture"}}})
	stderr := "2026/12/01 18:24:47 plugin [error]: noise\nmagpie: me@example.com is not signed in any more; token=sk-abc123 Authorization: Bearer abc.def eyJhbGciOiJSUzI1NiJ9abcdefghijklmnopqrstuvwxyz0123\n"
	err := restoreLocalCodexIdentity(context.Background(), home, func(context.Context, ...string) ([]byte, error) {
		return []byte(stderr), errors.New("exit status 1")
	})
	if err == nil {
		t.Fatal("restore succeeded")
	}
	text := err.Error()
	for _, leaked := range []string{"me@example.com", "sk-abc123", "abc.def", "eyJhbGci", "plugin [error]"} {
		if strings.Contains(text, leaked) {
			t.Fatalf("reason leaks %q: %s", leaked, text)
		}
	}
	if !strings.HasPrefix(text, "model account restoration failed: ") || !strings.Contains(text, "<account> is not signed in any more") {
		t.Fatalf("reason lost: %s", text)
	}
	err = restoreLocalCodexIdentity(context.Background(), home, func(context.Context, ...string) ([]byte, error) {
		return nil, errors.New("exit status 1")
	})
	if err == nil || !strings.HasSuffix(err.Error(), "exit status 1") {
		t.Fatalf("no stderr: %v", err)
	}
}

func TestRemoteStepFailureKeepsSummaryAndReason(t *testing.T) {
	err := remoteStepFailure("model account synchronization not confirmed", errors.New("remote command exited with status 1"), []byte("model account restoration failed: magpie accounts switch: <account> is kept access token only\n"))
	if err.Error() != "model account synchronization not confirmed: model account restoration failed: magpie accounts switch: <account> is kept access token only" {
		t.Fatal(err)
	}
	if err := remoteStepFailure("x", errors.New("remote command exited with status 1"), nil); err.Error() != "x: remote command exited with status 1" {
		t.Fatal(err)
	}
}

func TestBoundedBufferKeepsLimit(t *testing.T) {
	b := &boundedBuffer{limit: 4}
	if n, err := b.Write([]byte("abcdef")); n != 6 || err != nil || b.String() != "abcd" {
		t.Fatalf("%d %v %q", n, err, b.String())
	}
}

func writeIdentityLogins(t *testing.T, home string, entries []map[string]any) {
	t.Helper()
	root := filepath.Join(home, ".config/magpie")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(entries)
	if err := os.WriteFile(filepath.Join(root, "logins.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
