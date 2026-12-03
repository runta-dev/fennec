package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// ErrNativeAccountSignedOut reports that the agent has no saved sign-in at the
// requested location. Callers map it to a clear control fault.
var ErrNativeAccountSignedOut = errors.New("agent is not signed in")

// Agent env keys that can make an account view look signed in without a file.
var nativeAccountLogoutEnvKeys = map[string][]string{
	"codex":    {"OPENAI_API_KEY", "OPENAI_BASE_URL"},
	"claude":   {"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "MAX_THINKING_TOKENS", "CLAUDE_CODE_EFFORT_LEVEL", "CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING"},
	"cursor":   {"CURSOR_API_KEY"},
	"grok":     {"XAI_API_KEY"},
	"pi":       {"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "OPENROUTER_API_KEY", "GROQ_API_KEY", "XAI_API_KEY", "MISTRAL_API_KEY", "AZURE_OPENAI_API_KEY"},
	"opencode": {"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "OPENROUTER_API_KEY", "GROQ_API_KEY", "XAI_API_KEY", "MISTRAL_API_KEY"},
}

// ClearLocalNativeAccount removes the Mac agent's stored credentials (files and
// Keychain items Fennec can reach). Environment-only sign-ins are reported as
// still signed in so the caller can surface a clear error.
func ClearLocalNativeAccount(ctx context.Context, home, agent string) (NativeAccountView, error) {
	if !nativeAccountAgent(agent) {
		return NativeAccountView{}, fmt.Errorf("unsupported agent")
	}
	return clearLocalNativeAccount(ctx, NewNativeCredentialStore(ctx, home), agent)
}

// clearLocalNativeAccount takes the store so tests can supply the environment
// and Keychain instead of reading the host's shell, variables and Keychain.
func clearLocalNativeAccount(ctx context.Context, store NativeCredentialStore, agent string) (NativeAccountView, error) {
	if !nativeAccountAgent(agent) {
		return NativeAccountView{}, fmt.Errorf("unsupported agent")
	}
	before, err := localNativeAccountView(ctx, store, agent)
	if err != nil {
		return NativeAccountView{}, err
	}
	if before.Status != "signed_in" {
		return before, ErrNativeAccountSignedOut
	}
	if err := store.Clear(ctx, agent); err != nil {
		return NativeAccountView{}, err
	}
	after, err := localNativeAccountView(ctx, store, agent)
	if err != nil {
		return NativeAccountView{}, err
	}
	if after.Status == "signed_in" {
		return after, fmt.Errorf("agent is still signed in through environment variables")
	}
	after.Location = "local"
	return after, nil
}

// ClearCloudNativeAccount clears the cloud account for one agent. Isolated
// cloud login credentials are removed and the selection is cleared so a later
// explicit Mac opt-in can sync into the shared native root again. Shared
// native credentials are cleared in place. Mac-side sync opt-out is stored
// separately (SetCloudSyncPreference).
func ClearCloudNativeAccount(ctx context.Context, home, agent string) (NativeAccountView, error) {
	if !nativeAccountAgent(agent) {
		return NativeAccountView{}, fmt.Errorf("unsupported agent")
	}
	before, err := NativeCloudAccount(home, agent)
	if err != nil {
		return NativeAccountView{}, err
	}
	if before.Status != "signed_in" {
		return before, ErrNativeAccountSignedOut
	}
	err = withNativeLoginLock(ctx, home, func() error {
		root, selected, err := NativeAccountRoot(home, agent)
		if err != nil {
			return err
		}
		if err := clearNativeAccountRoot(root, agent); err != nil {
			return err
		}
		if selected {
			// Drop leftovers in the shared native root so clearing the
			// selection cannot resurrect a prior Mac sync as signed-in.
			shared := filepath.Join(home, ".local/fennec/native")
			if err := clearNativeAccountRoot(shared, agent); err != nil {
				return err
			}
			logins, err := readCloudLogins(home)
			if err != nil {
				return err
			}
			if _, ok := logins[agent]; ok {
				delete(logins, agent)
				raw, _ := json.Marshal(logins)
				if err := atomicCredential(filepath.Join(shared, ".cloud-logins.json"), raw); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return NativeAccountView{}, err
	}
	view, err := NativeCloudAccount(home, agent)
	if err != nil {
		return NativeAccountView{}, err
	}
	if view.Status == "signed_in" {
		return view, fmt.Errorf("agent is still signed in")
	}
	view.Location = "cloud"
	return view, nil
}

func nativeAccountAgent(agent string) bool {
	return map[string]bool{"codex": true, "claude": true, "pi": true, "kimi": true, "zcode": true, "cursor": true, "grok": true, "opencode": true, "agy": true}[agent]
}

func localNativeAccountView(ctx context.Context, store NativeCredentialStore, agent string) (NativeAccountView, error) {
	if agent == "zcode" {
		dir := filepath.Join(store.Source.dir("ZCODE_DATA_BASE_DIR", "."), ".zcode/v2")
		view := nativeAccountView(agent, func(name string) []byte {
			if name != zcodeCredentials {
				return nil
			}
			raw, _ := readNativeFile(filepath.Join(dir, "credentials.json"))
			return raw
		})
		view.Location = "local"
		return view, nil
	}
	source, err := store.Source.Gather(ctx, []string{agent})
	view := NativeAccountFromFiles(agent, source.Files)
	view.Location = "local"
	if err != nil || source.NativeProblems[agent] == "credentials_unavailable" {
		view.Status = "unavailable"
	}
	return view, nil
}

// Clear removes stored credentials for agent. Unlike Write, it may clear
// ReadOnly locations because the person asked to sign out.
func (st NativeCredentialStore) Clear(ctx context.Context, agent string) error {
	if !nativeAccountAgent(agent) {
		return fmt.Errorf("unsupported agent")
	}
	for _, location := range st.Locations([]string{agent}) {
		if err := st.clearLocation(ctx, location); err != nil {
			return err
		}
	}
	return nil
}

func (st NativeCredentialStore) clearLocation(ctx context.Context, location NativeCredentialLocation) error {
	if location.Name == cursorAuthFile && location.Service != "" {
		for _, service := range []string{"cursor-access-token", "cursor-refresh-token", "cursor-api-key"} {
			if err := st.deleteKeychain(ctx, service, "cursor-user"); err != nil {
				return err
			}
		}
	} else if location.Service != "" {
		if err := st.deleteKeychain(ctx, location.Service, location.Account); err != nil {
			return err
		}
	}
	if location.File == "" {
		return nil
	}
	if location.Lock != "" {
		lock, err := os.OpenFile(location.Lock, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
		if err == nil {
			defer lock.Close()
			_ = flockContext(ctx, lock)
			defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		}
	}
	if err := os.Remove(location.File); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (st NativeCredentialStore) deleteKeychain(ctx context.Context, service, account string) error {
	deleteFn := st.KeychainDelete
	if deleteFn == nil {
		deleteFn = deleteNativeKeychain
	}
	if err := deleteFn(ctx, service, account); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func deleteNativeKeychain(ctx context.Context, service, account string) error {
	if runtime.GOOS != "darwin" {
		return os.ErrNotExist
	}
	if !keychainNamePattern.MatchString(service) || account != "" && !keychainNamePattern.MatchString(account) {
		return fmt.Errorf("invalid Keychain item name")
	}
	step, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := []string{"delete-generic-password", "-s", service}
	if account != "" {
		args = append(args, "-a", account)
	}
	if err := exec.CommandContext(step, "/usr/bin/security", args...).Run(); err != nil {
		return os.ErrNotExist
	}
	return nil
}

func clearNativeAccountRoot(root, agent string) error {
	if agent == "zcode" {
		if err := os.Remove(filepath.Join(root, zcodeCredentials)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for name, owner := range nativeCredentialFiles {
		if owner != agent {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := stripNativeAccountEnv(filepath.Join(root, "env.json"), agent); err != nil {
		return err
	}
	if agent == "claude" {
		if err := stripClaudeSettingsEnv(filepath.Join(root, "claude/settings.json")); err != nil {
			return err
		}
	}
	return nil
}

func stripNativeAccountEnv(path, agent string) error {
	keys := nativeAccountLogoutEnvKeys[agent]
	if len(keys) == 0 {
		return nil
	}
	raw, err := readNativeFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	env := map[string]any{}
	if json.Unmarshal(raw, &env) != nil {
		return fmt.Errorf("invalid env.json")
	}
	changed := false
	for _, key := range keys {
		if _, ok := env[key]; ok {
			delete(env, key)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	data, _ := json.Marshal(env)
	return atomicCredential(path, data)
}

func stripClaudeSettingsEnv(path string) error {
	raw, err := readNativeFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	settings := map[string]any{}
	if json.Unmarshal(raw, &settings) != nil {
		return fmt.Errorf("invalid claude settings")
	}
	env, _ := settings["env"].(map[string]any)
	if len(env) == 0 {
		return nil
	}
	changed := false
	for _, key := range nativeAccountLogoutEnvKeys["claude"] {
		if _, ok := env[key]; ok {
			delete(env, key)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	settings["env"] = env
	data, _ := json.Marshal(settings)
	return atomicCredential(path, data)
}

// ClearNativeCloudPreference removes one agent from the Mac-side cloud login
// hint store. Absence is success.
func ClearNativeCloudPreference(directory, user, runtime, agent string) error {
	if agent == "" || strings.Contains(agent, "/") {
		return fmt.Errorf("invalid agent")
	}
	path, err := preferencePath(directory, user)
	if err != nil {
		return err
	}
	agents := NativeCloudLogins(directory, user, runtime)
	if _, ok := agents[agent]; !ok {
		return nil
	}
	delete(agents, agent)
	data, _ := json.Marshal(nativeLoginPreferences{Runtime: runtime, Agents: agents})
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return atomicCredential(filepath.Join(filepath.Dir(path), "native-accounts.json"), data)
}
