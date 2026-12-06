package setup

import (
	"context"
	"encoding/json"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
	"github.com/pelletier/go-toml/v2"
)

// A non-empty settings file edited on both computers always merges: every Mac key wins
// except the cloud's own model keys, and keys only the cloud has are kept.
func TestPropertyNativeSettingsEditedOnBothComputersMerge(t *testing.T) {
	cloudModelKeys := map[string][]string{
		"claude/settings.json": {"model"},
		"pi/settings.json":     {"defaultProvider", "defaultModel", "defaultThinkingLevel"},
		"claude/.claude.json":  nil,
		"codex/config.toml":    {"model", "model_reasoning_effort", "model_reasoning_summary", "model_verbosity"},
	}
	names := slices.Sorted(maps.Keys(cloudModelKeys))
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		name := proptest.Pick(r, names...)
		modelKeys := cloudModelKeys[name]
		keyPool := append([]string{"theme", "permissions", "oauthAccount", "hasCompletedOnboarding", "numStartups", "tipsHistory", "projects"}, modelKeys...)
		value := func() any {
			switch r.Intn(3) {
			case 0:
				return proptest.Printable(r, 16)
			case 1:
				return r.Intn(2) == 0
			}
			return map[string]any{proptest.Word(r, 6): proptest.Printable(r, 10)}
		}
		cloud, local := map[string]any{}, map[string]any{}
		for _, key := range keyPool {
			switch r.Intn(4) {
			case 0:
				cloud[key] = value()
			case 1:
				local[key] = value()
			case 2:
				cloud[key], local[key] = value(), value()
			}
		}
		for _, side := range []map[string]any{cloud, local} {
			if len(side) == 0 {
				side["theme"] = value()
			}
		}
		encode := func(cfg map[string]any) []byte {
			var data []byte
			var err error
			if strings.HasSuffix(name, ".toml") {
				data, err = toml.Marshal(cfg)
			} else {
				data, err = json.Marshal(cfg)
			}
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		decode := func(data []byte) map[string]any {
			var cfg map[string]any
			var err error
			if strings.HasSuffix(name, ".toml") {
				err = toml.Unmarshal(data, &cfg)
			} else {
				err = json.Unmarshal(data, &cfg)
			}
			if err != nil {
				t.Fatalf("%s merged into unreadable %q: %v", name, data, err)
			}
			return cfg
		}
		cloudData, localData := encode(cloud), encode(local)
		out, ok := mergeNativeSettings(name, cloudData, localData)
		if !ok {
			t.Fatalf("%s did not merge cloud %s with Mac %s", name, cloudData, localData)
		}
		merged := decode(out)
		want := decode(localData)
		for key, v := range decode(cloudData) {
			if _, exists := want[key]; !exists || slices.Contains(modelKeys, key) {
				want[key] = v
			}
		}
		if !jsonEqual(merged, want) {
			t.Fatalf("%s merged cloud %s and Mac %s into %s", name, cloudData, localData, out)
		}
	})
}

// When both computers refreshed the same sign-in, the copy whose access token
// expires later is kept (per provider for Pi), without asking the provider.
func TestPropertyNativeCredentialSameSignInKeepsLaterExpiry(t *testing.T) {
	check := nativeCredentialCheck
	t.Cleanup(func() { nativeCredentialCheck = check })
	nativeCredentialCheck = func(context.Context, string, string, string) bool { return false }
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		refresh := "rt-" + proptest.Word(r, 20)
		cloudExpiry, macExpiry := int64(1_700_000_000_000+r.Intn(1_000_000)), int64(1_700_000_000_000+r.Intn(1_000_000))
		if cloudExpiry == macExpiry {
			macExpiry++
		}
		want := "cloud"
		if macExpiry > cloudExpiry {
			want = "mac"
		}
		if r.Intn(2) == 0 {
			oauth := func(side string, expiry int64) []byte {
				data, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{"accessToken": side + "-" + proptest.Word(r, 12), "refreshToken": refresh, "expiresAt": expiry}})
				return data
			}
			cloud, mac := oauth("cloud", cloudExpiry), oauth("mac", macExpiry)
			out, ok := resolveNativeCredential(context.Background(), "claude/.credentials.json", cloud, mac)
			if !ok || string(out) != map[string]string{"cloud": string(cloud), "mac": string(mac)}[want] {
				t.Fatalf("cloud %s, Mac %s resolved to %s (%v), want the %s copy", cloud, mac, out, ok, want)
			}
			return
		}
		provider := proptest.Pick(r, "anthropic", "openai-codex", "github-copilot")
		entry := func(side string, expiry int64) map[string]any {
			return map[string]any{"type": "oauth", "access": side + "-" + proptest.Word(r, 12), "refresh": refresh, "expires": expiry}
		}
		cloudEntry, macEntry := entry("cloud", cloudExpiry), entry("mac", macExpiry)
		other := map[string]any{"type": "api_key", "key": proptest.Word(r, 16)}
		cloud, _ := json.Marshal(map[string]any{provider: cloudEntry, "openrouter": other})
		mac, _ := json.Marshal(map[string]any{provider: macEntry})
		out, ok := resolveNativeCredential(context.Background(), "pi/auth.json", cloud, mac)
		if !ok {
			t.Fatalf("Pi %s sign-in refreshed on both computers is undecidable", provider)
		}
		var merged map[string]any
		if err := json.Unmarshal(out, &merged); err != nil {
			t.Fatal(err)
		}
		if !jsonEqual(merged[provider], map[string]any{"cloud": cloudEntry, "mac": macEntry}[want]) || !jsonEqual(merged["openrouter"], other) {
			t.Fatalf("Pi cloud %s, Mac %s resolved to %s, want the %s %s entry", cloud, mac, out, want, provider)
		}
	})
}
