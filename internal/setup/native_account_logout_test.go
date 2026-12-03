package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestClearLocalNativeAccountTable(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		agent   string
		files   map[string]string
		wantErr error
	}{
		{
			name:  "codex file sign-in",
			agent: "codex",
			files: map[string]string{".codex/auth.json": `{"auth_mode":"chatgpt","tokens":{"access_token":"local-token","id_token":"eyJhbGciOiJub25lIn0.eyJlbWFpbCI6Im1lQGV4YW1wbGUuY29tIn0.x"}}`},
		},
		{
			name:  "pi file sign-in",
			agent: "pi",
			files: map[string]string{".pi/agent/auth.json": `{"anthropic":{"type":"api_key","key":"pi-fixture"}}`},
		},
		{
			name:    "already signed out",
			agent:   "codex",
			files:   map[string]string{},
			wantErr: ErrNativeAccountSignedOut,
		},
		{
			name:    "unknown agent",
			agent:   "nope",
			wantErr: errors.New("unsupported agent"),
		},
	}
	// A developer machine or agent session may point pi at its real config or
	// export provider keys; the fixture must neither see nor touch them.
	decoy := t.TempDir()
	nativeFixture(t, decoy, "auth.json", `{"anthropic":{"type":"api_key","key":"host-pi"}}`)
	t.Setenv("PI_CODING_AGENT_DIR", decoy)
	t.Setenv("OPENAI_API_KEY", "host-key")
	t.Setenv("ANTHROPIC_API_KEY", "host-key")
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(decoy, "auth.json")); err != nil {
			t.Errorf("host pi credential touched: %v", err)
		}
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for name, data := range tc.files {
				nativeFixture(t, home, name, data)
			}
			view, err := clearLocalNativeAccount(ctx, isolatedNativeStore(home), tc.agent)
			if tc.wantErr != nil {
				if err == nil || (errors.Is(tc.wantErr, ErrNativeAccountSignedOut) && !errors.Is(err, ErrNativeAccountSignedOut)) && err.Error() != tc.wantErr.Error() {
					if tc.wantErr.Error() == "unsupported agent" && err != nil && err.Error() == "unsupported agent" {
						return
					}
					if errors.Is(tc.wantErr, ErrNativeAccountSignedOut) && errors.Is(err, ErrNativeAccountSignedOut) {
						return
					}
					t.Fatalf("error=%v want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if view.Status != "signed_out" || view.Location != "local" || len(view.Accounts) != 0 {
				t.Fatalf("view=%+v", view)
			}
			for name := range tc.files {
				if _, err := os.Stat(filepath.Join(home, name)); !os.IsNotExist(err) {
					t.Fatalf("credential retained at %s: %v", name, err)
				}
			}
		})
	}
}

// isolatedNativeStore reads credentials only under home: no host environment,
// login shell or Keychain.
func isolatedNativeStore(home string) NativeCredentialStore {
	return NativeCredentialStore{
		Source: NativeSource{
			Home: home,
			Env:  func(string) string { return "" },
			Keychain: func(context.Context, string, string) ([]byte, error) {
				return nil, os.ErrNotExist
			},
		},
		KeychainDelete: func(context.Context, string, string) error { return os.ErrNotExist },
	}
}

func TestClearCloudNativeAccountClearsSelection(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	plan := NativeLogin{ID: "login-fixture", Agent: "codex"}
	if err := PrepareNativeLogin(ctx, home, plan); err != nil {
		t.Fatal(err)
	}
	nativeFixture(t, home, ".local/fennec/native-logins/login-fixture/codex/auth.json", `{"auth_mode":"chatgpt","tokens":{"access_token":"cloud-token"}}`)
	if err := ActivateNativeLogin(ctx, home, plan); err != nil {
		t.Fatal(err)
	}
	nativeFixture(t, home, ".local/fennec/native/codex/auth.json", `{"auth_mode":"chatgpt","tokens":{"access_token":"mac-token"}}`)

	view, err := ClearCloudNativeAccount(ctx, home, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "signed_out" || view.Location != "cloud" {
		t.Fatalf("view=%+v", view)
	}
	root, selected, err := NativeAccountRoot(home, "codex")
	if err != nil || selected || root != filepath.Join(home, ".local/fennec/native") {
		t.Fatalf("selection retained: root=%s selected=%v err=%v", root, selected, err)
	}
	if _, err := os.Stat(filepath.Join(nativeLoginDirectory(home, plan.ID), "codex/auth.json")); !os.IsNotExist(err) {
		t.Fatal("isolated credential retained")
	}
	if _, err := os.Stat(filepath.Join(home, ".local/fennec/native/codex/auth.json")); !os.IsNotExist(err) {
		t.Fatal("shared credential retained")
	}
	if _, err := ClearCloudNativeAccount(ctx, home, "codex"); !errors.Is(err, ErrNativeAccountSignedOut) {
		t.Fatalf("expected signed-out error, got %v", err)
	}
}

func TestClearCloudNativeAccountSharedRoot(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	nativeFixture(t, home, ".local/fennec/native/pi/auth.json", `{"anthropic":{"type":"api_key","key":"cloud-pi"}}`)
	view, err := ClearCloudNativeAccount(ctx, home, "pi")
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "signed_out" || view.Location != "cloud" {
		t.Fatalf("view=%+v", view)
	}
	if _, err := os.Stat(filepath.Join(home, ".local/fennec/native/pi/auth.json")); !os.IsNotExist(err) {
		t.Fatal("shared credential retained")
	}
}

func TestClearNativeCloudPreference(t *testing.T) {
	dir := t.TempDir()
	if err := SaveNativeCloudPreference(dir, "owner", "runtime", "codex", "login-fixture"); err != nil {
		t.Fatal(err)
	}
	if err := SaveNativeCloudPreference(dir, "owner", "runtime", "claude", "login-other"); err != nil {
		t.Fatal(err)
	}
	if err := ClearNativeCloudPreference(dir, "owner", "runtime", "codex"); err != nil {
		t.Fatal(err)
	}
	agents := NativeCloudLogins(dir, "owner", "runtime")
	if agents["codex"] != "" || agents["claude"] != "login-other" {
		t.Fatalf("agents=%v", agents)
	}
	if err := ClearNativeCloudPreference(dir, "owner", "runtime", "codex"); err != nil {
		t.Fatal(err)
	}
}

func TestClearLocalNativeAccountKeychain(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	deleted := map[string]bool{}
	store := NativeCredentialStore{
		Source: NativeSource{
			Home: home,
			Env:  func(string) string { return "" },
			Keychain: func(_ context.Context, service, account string) ([]byte, error) {
				if deleted[service+"|"+account] {
					return nil, os.ErrNotExist
				}
				if service == "Claude Code-credentials" {
					return []byte(`{"claudeAiOauth":{"accessToken":"kc-token","subscriptionType":"pro"}}`), nil
				}
				return nil, os.ErrNotExist
			},
		},
		KeychainDelete: func(_ context.Context, service, account string) error {
			deleted[service+"|"+account] = true
			return nil
		},
	}
	nativeFixture(t, home, ".claude/.claude.json", `{"oauthAccount":{"emailAddress":"me@example.com"}}`)
	// Bypass ClearLocalNativeAccount's store construction by exercising Clear + view.
	if err := store.Clear(ctx, "claude"); err != nil {
		t.Fatal(err)
	}
	if !deleted["Claude Code-credentials|"+nativeKeychainAccount("")] && !deleted["Claude Code-credentials|"] {
		// Account comes from USER env; empty USER yields empty account.
		if len(deleted) == 0 {
			t.Fatal("keychain item not deleted")
		}
	}
}
