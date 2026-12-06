package runtime

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fennec/internal/proptest"

	"github.com/klauspost/compress/zstd"
)

type rolloutProviderConn struct {
	net.Conn
	label, codexHome string
}

func (conn rolloutProviderConn) StreamLabel() string { return conn.label }
func (conn rolloutProviderConn) CodexHome() string   { return conn.codexHome }

// A cloud rollout recorded under the openai provider is continued through Magpie exactly when ChatGPT's app-server runs with the Magpie provider, changing only the provider fields and keeping the file's compression.
func TestPropertyChatGPTRolloutsAdoptMagpieProviderOnlyInMagpieMode(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		codexHome := t.TempDir()
		magpieConfig := r.Intn(2) == 0
		config := "model = 'zai/glm-5.3'\n"
		if magpieConfig {
			config += "\n[model_providers.magpie]\nbase_url = 'http://127.0.0.1:3425/v1'\n"
		}
		os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0600)
		label := proptest.Pick(r, CodexAppServerGateway, CodexAppServerNative)
		local, remote := net.Pipe()
		t.Cleanup(func() { local.Close(); remote.Close() })
		filter := NewChatGPTPathFilter(rolloutProviderConn{Conn: local, label: label, codexHome: codexHome}, t.TempDir(), "").(*chatgptPathFilter)

		var lines []map[string]any
		var plain []byte
		for count := 1 + r.Intn(5); count > 0; count-- {
			payload := map[string]any{"text": proptest.Pick(r, "uses openai", "model_provider", proptest.Word(r, 6))}
			for _, field := range []string{"model_provider", "model_provider_id"} {
				if r.Intn(3) != 0 {
					payload[field] = proptest.Pick(r, "openai", "magpie", "anthropic")
				}
			}
			line := map[string]any{"type": proptest.Pick(r, "session_meta", "turn_context", "response_item"), "payload": payload}
			encoded, _ := json.Marshal(line)
			plain = append(append(plain, encoded...), '\n')
			lines = append(lines, line)
		}
		compressed := r.Intn(2) == 0
		name := "rollout-2026-11-13T00-00-00-0193.jsonl"
		data := plain
		if compressed {
			name += ".zst"
			encoder, _ := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
			data = encoder.EncodeAll(plain, nil)
			encoder.Close()
		}
		path := filepath.Join(codexHome, "sessions", name)
		os.MkdirAll(filepath.Dir(path), 0700)
		os.WriteFile(path, data, 0600)

		if err := filter.adoptProvider(path); err != nil {
			t.Fatal(err)
		}
		stored, _ := os.ReadFile(path)
		forced := label == CodexAppServerGateway && magpieConfig
		if !forced || !bytes.Contains(plain, []byte(`"model_provider":"openai"`)) {
			if !bytes.Equal(stored, data) {
				t.Fatalf("label %s magpie=%v: rollout changed\n%s", label, magpieConfig, plain)
			}
			return
		}
		if compressed {
			decoder, _ := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
			decoded, err := decoder.DecodeAll(stored, nil)
			decoder.Close()
			if err != nil {
				t.Fatalf("compressed rollout no longer zstd: %v", err)
			}
			stored = decoded
		}
		var got []map[string]any
		for _, line := range strings.Split(strings.TrimSuffix(string(stored), "\n"), "\n") {
			var decoded map[string]any
			if err := json.Unmarshal([]byte(line), &decoded); err != nil {
				t.Fatalf("rollout line %q: %v", line, err)
			}
			got = append(got, decoded)
		}
		for _, line := range lines {
			payload := line["payload"].(map[string]any)
			for _, field := range []string{"model_provider", "model_provider_id"} {
				if payload[field] == "openai" {
					payload[field] = "magpie"
				}
			}
		}
		normalized, _ := json.Marshal(lines)
		var want []map[string]any
		json.Unmarshal(normalized, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("rollout\n%s\nbecame\n%s", plain, stored)
		}
	})
}
