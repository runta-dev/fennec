package board

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func magpieList(t *testing.T) []MagpieModel {
	t.Helper()
	no := false
	return []MagpieModel{
		{ID: "group/never-stuck", Name: "Never stuck", Label: "Never stuck · routing group"},
		{ID: "auto/claude-opus-5-5", Name: "Claude Opus 5.5", Label: "Claude Opus 5.5 · routing group"},
		{ID: "codex/gpt-6.2-sol", Name: "GPT-6.2-Sol", Label: "GPT-6.2-Sol · Codex"},
		{ID: "codex/gpt-6-astra", Name: "GPT-6-Astra", Label: "GPT-6-Astra · Codex"},
		{ID: "cursor/auto-smart", Name: "Auto", Label: "Auto · Cursor"},
		{ID: "cursor/grok-4.7@256k", Name: "Grok 4.7 @ 256k", Label: "Grok 4.7 @ 256k · Cursor"},
		{ID: "jarvis/tiny", Name: "Tiny", Label: "Tiny · Jarvis", ToolCall: &no},
		{ID: "zai/glm-5.3", Name: "GLM-5.3", Label: "GLM-5.3 · Z.ai"},
		{ID: "claude/claude-fable-5-2", Name: "Claude Fable 5.2", Label: "Claude Fable 5.2 · Claude Code"},
		{ID: "claude/claude-opus-5-5", Name: "Claude Opus 5.5", Label: "Claude Opus 5.5 · Claude Code"},
	}
}

func rows(os []ModelOption) string {
	var out []string
	for _, o := range os {
		out = append(out, o.ProviderName+"="+o.Model)
	}
	return strings.Join(out, ", ")
}

// FEN-650: the list is built from Magpie's, one model per provider, never
// written down: routing groups and models that can't call tools are left
// out; Claude and Codex run on the models the owner agent was tuned on.
func TestModelOptionsFromMagpie(t *testing.T) {
	got := rows(ModelOptions(magpieList(t)))
	want := "Codex=codex/gpt-6-astra, Cursor=cursor/auto-smart, Z.ai=zai/glm-5.3, Claude Code=claude/claude-opus-5-5"
	if got != want {
		t.Fatalf("options\n got %s\nwant %s", got, want)
	}
	if got := rows(OrderModels(ModelOptions(magpieList(t)), nil)); !strings.HasPrefix(got, "Claude Code=claude/claude-opus-5-5, Codex=codex/gpt-6-astra, Cursor") {
		t.Fatalf("default order %s", got)
	}
	if got := rows(OrderModels(ModelOptions(magpieList(t)), []string{"zai", "codex"})); got != "Z.ai=zai/glm-5.3, Codex=codex/gpt-6-astra, Claude Code=claude/claude-opus-5-5, Cursor=cursor/auto-smart" {
		t.Fatalf("set order %s", got)
	}
}

// FEN-650: the order is saved on the board and survives a restart (a new
// Store on the same home); bad ids are refused; the model in use is written
// only when it changes.
func TestModelOrderSaved(t *testing.T) {
	home := t.TempDir()
	s := Store{Home: home}
	if s.ModelOrder() != nil {
		t.Fatal("an order before any was set")
	}
	if err := s.SetModelOrder([]string{"Codex", "claude", "codex", "cursor"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(Store{Home: home}.ModelOrder(), ","); got != "codex,claude,cursor" {
		t.Fatalf("after restart %s", got)
	}
	for _, bad := range [][]string{nil, {""}, {"../x"}, {"a b"}} {
		if s.SetModelOrder(bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := s.SetModelInUse("codex/gpt-6-astra", "first in the model order"); err != nil {
		t.Fatal(err)
	}
	at := s.ModelInUse().At
	if err := s.SetModelInUse("codex/gpt-6-astra", "again"); err != nil {
		t.Fatal(err)
	}
	if got := s.ModelInUse(); got.Model != "codex/gpt-6-astra" || got.Why != "first in the model order" || !got.At.Equal(at) {
		t.Fatalf("rewritten without a change: %+v", got)
	}
}

// FEN-650: GET and POST /v1/model_order; the Usages accounts follow the
// person's order.
func TestModelOrderHTTP(t *testing.T) {
	s := Store{Home: t.TempDir()}
	magpieModels.mu.Lock()
	savedList, savedAt := magpieModels.last, magpieModels.at
	magpieModels.last, magpieModels.at = magpieList(t), time.Now()
	magpieModels.mu.Unlock()
	t.Cleanup(func() {
		magpieModels.mu.Lock()
		magpieModels.last, magpieModels.at = savedList, savedAt
		magpieModels.mu.Unlock()
	})
	call := func(method, body string) ModelOrderView {
		t.Helper()
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(method, "http://board.fennec/v1/model_order", strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
		var v ModelOrderView
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := call("GET", "")
	if v.Custom || len(v.Models) != 4 || v.Models[0].Provider != "claude" {
		t.Fatalf("default view %+v", v)
	}
	v = call("POST", `{"providers":["cursor","codex","claude","zai"]}`)
	if !v.Custom || rows(v.Models) != "Cursor=cursor/auto-smart, Codex=codex/gpt-6-astra, Claude Code=claude/claude-opus-5-5, Z.ai=zai/glm-5.3" {
		t.Fatalf("saved view %+v", v)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "http://board.fennec/v1/model_order", strings.NewReader(`{"providers":[]}`)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty order: %d", w.Code)
	}
	u := s.inModelOrder(Usage{Providers: []ProviderUsage{{Provider: "claude"}, {Provider: "codex"}, {Provider: "cursor"}}})
	if u.Providers[0].Provider != "cursor" || u.Providers[1].Provider != "codex" {
		t.Fatalf("usages order %+v", u.Providers)
	}
}
