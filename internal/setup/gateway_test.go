package setup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGatewayRouteValidation(t *testing.T) {
	for _, route := range []GatewayRoute{{Provider: "p", Model: "m"}, {Provider: "p", Model: "m", Agents: []string{"bad"}}, {Provider: "p", Model: "m", Agents: []string{"codex", "codex"}}, {Provider: "p\ncmd", Model: "m", Agents: []string{"codex"}}} {
		if _, err := GatewayRouteScript(route); err == nil {
			t.Fatal("invalid route accepted")
		}
	}
}
func TestGatewayRouteQuotesAndPreflights(t *testing.T) {
	s, err := GatewayRouteScript(GatewayRoute{Provider: "provider", Model: "model'$(touch /tmp/unsafe)", Agents: []string{"claude", "codex", "pi", "opencode"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, `'"'"'`) || !strings.Contains(s, "verify-gateway-model") || strings.Index(s, "verify-gateway-model") > strings.Index(s, "magpie 'claude'") {
		t.Fatal("missing quote/preflight")
	}
}

// `magpie codex provider/model` can change the subagent instead of the primary
// model, so every write must name the model field explicitly.
func TestGatewayRouteWritesNameTheModelField(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	os.MkdirAll(bin, 0700)
	terminal := filepath.Join(home, ".local/fennec/bin/fennec-terminal")
	os.MkdirAll(filepath.Dir(terminal), 0700)
	os.WriteFile(terminal, []byte("#!/bin/sh\nexit 0\n"), 0700)
	cli := "#!/bin/sh\nif [ \"$2\" = model ] && [ $# -eq 2 ]; then printf '%s model other/model\\n' \"$1\"; else printf '%s|' \"$@\" >> \"$HOME/writes\"; printf '\\n' >> \"$HOME/writes\"; fi\n"
	os.WriteFile(filepath.Join(bin, "magpie"), []byte(cli), 0700)
	agents := []string{"claude", "codex", "pi", "opencode", "kimi", "grok"}
	script, err := GatewayRouteScript(GatewayRoute{Provider: "provider", Model: "model", Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("sh", "-s")
	command.Stdin = strings.NewReader(script)
	command.Env = append(os.Environ(), "HOME="+home)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, output)
	}
	data, err := os.ReadFile(filepath.Join(home, "writes"))
	if err != nil {
		t.Fatal(err)
	}
	writes := strings.Fields(string(data))
	if len(writes) != len(agents) {
		t.Fatalf("writes = %q", writes)
	}
	for i, write := range writes {
		want := agents[i] + "|model|provider/model|"
		if agents[i] == "kimi" {
			want = "kimi|model|magpie/provider/model|"
		}
		if write != want {
			t.Fatalf("magpie argv = %q, want %q", write, want)
		}
	}
}

// Execute the generated shell against controlled tools. The fake gateway accepts
// the preflight; the fake CLI records mutations but serves real model readbacks.
func TestGatewayReconcileSkipsMatchingModels(t *testing.T) {
	for _, matching := range []bool{true, false} {
		t.Run(fmt.Sprint(matching), func(t *testing.T) {
			home := t.TempDir()
			bin := filepath.Join(home, ".local/bin")
			os.MkdirAll(bin, 0700)
			terminal := filepath.Join(home, ".local/fennec/bin/fennec-terminal")
			os.MkdirAll(filepath.Dir(terminal), 0700)
			os.WriteFile(terminal, []byte("#!/bin/sh\ntest \"$1\" = verify-gateway-model\n"), 0700)
			current := "other/model"
			if matching {
				current = "magpie/provider/model"
			}
			cli := "#!/bin/sh\nif [ \"$2\" = model ] && [ $# -eq 2 ]; then printf '%s model %s\\n' \"$1\" " + shellQuote(current) + "; else printf '%s\\n' \"$1\" >> \"$HOME/writes\"; fi\n"
			os.WriteFile(filepath.Join(bin, "magpie"), []byte(cli), 0700)
			script, err := GatewayRouteScript(GatewayRoute{Provider: "provider", Model: "model", Agents: []string{"claude", "codex", "pi", "opencode"}})
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command("sh", "-s")
			command.Stdin = strings.NewReader(script)
			command.Env = append(os.Environ(), "HOME="+home)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, output)
			}
			data, err := os.ReadFile(filepath.Join(home, "writes"))
			if matching {
				if !os.IsNotExist(err) {
					t.Fatalf("matching models rewritten: %s", data)
				}
			} else if err != nil || len(strings.Fields(string(data))) != 4 {
				t.Fatalf("missing route repairs: %s %v", data, err)
			}
		})
	}
}
