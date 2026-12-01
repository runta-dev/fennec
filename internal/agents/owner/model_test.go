package owner

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func quotaOf(now time.Time, used map[string]float64) *Usage {
	u := &Usage{}
	for provider, v := range used {
		reset := now.Add(2 * 24 * time.Hour)
		u.Providers = append(u.Providers, UsageProvider{Provider: provider, Name: provider,
			Windows: []UsageWindow{{Name: "7 days", Used: v, ResetsAt: &reset, WindowSecs: 7 * 86400}}})
	}
	return u
}

// FEN-485 (#800): Codex, then Claude, then the others, as the Usages tab;
// a provider whose allowance is tight, a model Magpie doesn't list or one
// that just failed is passed over; with nothing left it still answers.
func TestModelChoiceFollowsTheProviderOrder(t *testing.T) {
	now := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	ok := func(string) modelState { return modelState{} }
	models := []string{"zai/glm-5.3", ClaudeModel, CodexModel} // the order here doesn't count
	cases := []struct {
		name  string
		state func(string) modelState
		u     *Usage
		want  string
	}{
		{"no reading", ok, nil, CodexModel},
		{"room everywhere", ok, quotaOf(now, map[string]float64{"codex": 2, "claude": 10}), CodexModel},
		{"codex tight", ok, quotaOf(now, map[string]float64{"codex": 95, "claude": 10}), ClaudeModel},
		{"codex and claude tight", ok, quotaOf(now, map[string]float64{"codex": 95, "claude": 93}), "zai/glm-5.3"},
		{"all tight", ok, quotaOf(now, map[string]float64{"codex": 95, "claude": 93, "zai": 100}), CodexModel},
		{"claude tight only", ok, quotaOf(now, map[string]float64{"codex": 2, "claude": 93}), CodexModel},
		{"codex unlisted", func(m string) modelState { return modelState{unlisted: m == CodexModel} }, nil, ClaudeModel},
		{"codex failed", func(m string) modelState { return modelState{down: m == CodexModel} }, nil, ClaudeModel},
		{"all tight, codex failed", func(m string) modelState { return modelState{down: m == CodexModel} },
			quotaOf(now, map[string]float64{"codex": 95, "claude": 93, "zai": 100}), ClaudeModel},
	}
	for _, c := range cases {
		if got := chooseModel(models, c.state, c.u, now); got.Model != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, got.Model, got.Why, c.want)
		}
	}
	// One account with room is enough: Magpie spreads calls over them.
	u := quotaOf(now, map[string]float64{"codex": 95, "claude": 10})
	u.Providers = append(u.Providers, UsageProvider{Provider: "codex", Windows: []UsageWindow{{Name: "7 days", Used: 2}}})
	if got := chooseModel(models, ok, u, now); got.Model != CodexModel {
		t.Errorf("a second codex account with room: %s", got.Model)
	}
}

// The owner agent's quota level is capped by the provider it runs on now.
func TestQuotaLevelFollowsTheOwnersProvider(t *testing.T) {
	now := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	u := quotaOf(now, map[string]float64{"codex": 2, "claude": 93})
	if got := u.Level(now); got != QuotaTight {
		t.Fatalf("on claude: %s", got)
	}
	u.Own = "codex"
	if got := u.Level(now); got == QuotaTight {
		t.Fatalf("on codex: %s", got)
	}
}

// End to end: the run goes on Codex, says so in its system prompt and its
// post; when Codex refuses, the same run starts again on Claude, and Codex
// is passed over for a while.
func TestRunsOnCodexAndFallsBackToClaude(t *testing.T) {
	s, p := setup(t)
	s.Now = nil
	f := newFakeMagpie(t)
	f.listed = []string{ClaudeModel, CodexModel, "cursor/auto"}
	var mu sync.Mutex
	refuse := false
	f.answer = func(r *http.Request, q fakeRequest) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		if refuse && q.Model == CodexModel {
			return map[string]any{"error": map[string]any{"message": "codex: usage limit reached"}}
		}
		if q.Messages[len(q.Messages)-1]["role"] == "user" {
			return toolAnswer([2]string{"post", `{"text":"hi from ` + q.Model + `"}`})
		}
		return textAnswer("done")
	}
	m := f.magpie()
	m.models = OwnerModels
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runOwner(t, ctx, Runner{Store: s, Magpie: m, Agenda: AgendaConfig{Off: true}})
	lastAgent := func() (string, string) {
		c, _ := s.Main(p.ID)
		if m := c.Messages[len(c.Messages)-1]; m.Agent && !c.Working {
			return m.Body, m.Model
		}
		return "", ""
	}
	s.PostMain(p.ID, "shiqimei", "Which model are you?", false)
	waitFor(t, 5*time.Second, func() bool { b, _ := lastAgent(); return b != "" })
	body, model := lastAgent()
	if body != "hi from "+CodexModel || model != CodexModel {
		t.Fatalf("first reply %q on %q", body, model)
	}
	first := f.calls()[0]
	if sys, _ := first.Messages[0]["content"].(string); !strings.Contains(sys, "You run on the model CODEX/GPT-6-ASTRA (codex/gpt-6-astra)") {
		t.Fatalf("system prompt doesn't name the model: …%s", sys[max(0, len(sys)-200):])
	}

	mu.Lock()
	refuse = true
	mu.Unlock()
	n := len(f.calls())
	s.PostMain(p.ID, "shiqimei", "And now?", false)
	waitFor(t, 5*time.Second, func() bool { b, _ := lastAgent(); return b == "hi from "+ClaudeModel })
	if _, model := lastAgent(); model != ClaudeModel {
		t.Fatalf("fallback reply on %q", model)
	}
	calls := f.calls()[n:]
	if calls[0].Model != CodexModel || calls[1].Model != ClaudeModel || len(calls[1].Messages) != 2 {
		t.Fatalf("fallback calls: %s (%d) then %s (%d messages)", calls[0].Model, len(calls[0].Messages), calls[1].Model, len(calls[1].Messages))
	}
	if !m.state(CodexModel, time.Now()).down || m.Current() != ClaudeModel {
		t.Fatalf("codex not passed over: %+v, current %s", m.state(CodexModel, time.Now()), m.Current())
	}
	// The next message stays on Claude while Codex is passed over.
	n = len(f.calls())
	s.PostMain(p.ID, "shiqimei", "Still there?", false)
	waitFor(t, 5*time.Second, func() bool { return len(f.calls()) > n+1 })
	if got := f.calls()[n].Model; got != ClaudeModel {
		t.Fatalf("next run on %s", got)
	}
}
