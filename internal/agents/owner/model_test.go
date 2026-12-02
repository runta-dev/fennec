package owner

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/board"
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

// FEN-485 (#944): the owner agent prefers Claude, then Codex, then the others;
// a provider whose allowance is tight, a model Magpie doesn't list or one
// that just failed is passed over; with nothing left it still answers.
func TestModelChoiceFollowsTheProviderOrder(t *testing.T) {
	now := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	ok := func(string) modelState { return modelState{} }
	models := []string{"zai/glm-5.3", CodexModel, ClaudeModel} // the order here doesn't count
	cases := []struct {
		name  string
		state func(string) modelState
		u     *Usage
		want  string
	}{
		{"no reading", ok, nil, ClaudeModel},
		{"room everywhere", ok, quotaOf(now, map[string]float64{"claude": 2, "codex": 10}), ClaudeModel},
		{"claude tight", ok, quotaOf(now, map[string]float64{"claude": 95, "codex": 10}), CodexModel},
		{"codex and codex tight", ok, quotaOf(now, map[string]float64{"claude": 95, "codex": 93}), "zai/glm-5.3"},
		{"all tight", ok, quotaOf(now, map[string]float64{"claude": 95, "codex": 93, "zai": 100}), ClaudeModel},
		{"codex tight only", ok, quotaOf(now, map[string]float64{"claude": 2, "codex": 93}), ClaudeModel},
		{"claude unlisted", func(m string) modelState { return modelState{unlisted: m == ClaudeModel} }, nil, CodexModel},
		{"claude failed", func(m string) modelState { return modelState{down: m == ClaudeModel} }, nil, CodexModel},
		{"all tight, claude failed", func(m string) modelState { return modelState{down: m == ClaudeModel} },
			quotaOf(now, map[string]float64{"claude": 95, "codex": 93, "zai": 100}), CodexModel},
	}
	for _, c := range cases {
		if got := chooseModel(models, c.state, c.u, now); got.Model != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, got.Model, got.Why, c.want)
		}
	}
	// One account with room is enough: Magpie spreads calls over them.
	u := quotaOf(now, map[string]float64{"claude": 95, "codex": 10})
	u.Providers = append(u.Providers, UsageProvider{Provider: "claude", Windows: []UsageWindow{{Name: "7 days", Used: 2}}})
	if got := chooseModel(models, ok, u, now); got.Model != ClaudeModel {
		t.Errorf("a second claude account with room: %s", got.Model)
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

// FEN-512: a run that starts while the start-up check is still reading
// Magpie's model list waits for the list, so its system prompt names the
// model as Magpie lists it, not by its bare id.
func TestFirstRunNamesTheModelBeforeTheListArrives(t *testing.T) {
	s, p := setup(t)
	f := newFakeMagpie(t)
	f.modelsDelay = 300 * time.Millisecond
	f.answer = func(r *http.Request, q fakeRequest) map[string]any {
		return toolAnswer([2]string{"post", `{"text":"hi"}`})
	}
	m := f.magpie()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.PostMain(p.ID, "shiqimei", "Which model are you?", false)
	runOwner(t, ctx, Runner{Store: s, Magpie: m, Agenda: AgendaConfig{Off: true}})
	waitFor(t, 5*time.Second, func() bool { return len(f.calls()) > 0 })
	sys, _ := f.calls()[0].Messages[0]["content"].(string)
	if want := "You run on the model " + strings.ToUpper(ClaudeModel) + " (" + ClaudeModel + ")"; !strings.Contains(sys, want) {
		t.Fatalf("system prompt doesn't name the model: …%s", sys[max(0, len(sys)-200):])
	}
}

// End to end: the run goes on Claude, says so in its system prompt and its
// post; when Claude refuses, the same run starts again on Codex, and Claude
// is passed over for a while.
func TestRunsOnClaudeAndFallsBackToCodex(t *testing.T) {
	s, p := setup(t)
	s.Now = nil
	f := newFakeMagpie(t)
	f.listed = []string{CodexModel, ClaudeModel, "cursor/auto"}
	var mu sync.Mutex
	refuse := false
	f.answer = func(r *http.Request, q fakeRequest) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		if refuse && q.Model == ClaudeModel {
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
	if body != "hi from "+ClaudeModel || model != ClaudeModel {
		t.Fatalf("first reply %q on %q", body, model)
	}
	first := f.calls()[0]
	if sys, _ := first.Messages[0]["content"].(string); !strings.Contains(sys, "You run on the model CLAUDE/CLAUDE-OPUS-5-5 (claude/claude-opus-5-5)") {
		t.Fatalf("system prompt doesn't name the model: …%s", sys[max(0, len(sys)-200):])
	}

	mu.Lock()
	refuse = true
	mu.Unlock()
	n := len(f.calls())
	s.PostMain(p.ID, "shiqimei", "And now?", false)
	waitFor(t, 5*time.Second, func() bool { b, _ := lastAgent(); return b == "hi from "+CodexModel })
	if _, model := lastAgent(); model != CodexModel {
		t.Fatalf("fallback reply on %q", model)
	}
	calls := f.calls()[n:]
	if calls[0].Model != ClaudeModel || calls[1].Model != CodexModel || len(calls[1].Messages) != 2 {
		t.Fatalf("fallback calls: %s (%d) then %s (%d messages)", calls[0].Model, len(calls[0].Messages), calls[1].Model, len(calls[1].Messages))
	}
	if !m.state(ClaudeModel, time.Now()).down || m.Current() != CodexModel {
		t.Fatalf("claude not passed over: %+v, current %s", m.state(ClaudeModel, time.Now()), m.Current())
	}
	// The next message stays on Codex while Claude is passed over.
	n = len(f.calls())
	s.PostMain(p.ID, "shiqimei", "Still there?", false)
	waitFor(t, 5*time.Second, func() bool { return len(f.calls()) > n+1 })
	if got := f.calls()[n].Model; got != CodexModel {
		t.Fatalf("next run on %s", got)
	}
}

// #944: the owner agent's order is its own; the Usages tab's stays Codex
// first.
func TestOwnerOrderIsNotTheUsagesOrder(t *testing.T) {
	if got := orderedModels([]string{"zai/glm-5.3", CodexModel, "cursor/x", ClaudeModel}); !slices.Equal(got, []string{ClaudeModel, CodexModel, "zai/glm-5.3", "cursor/x"}) {
		t.Fatalf("owner order %v", got)
	}
	if board.ProviderRank("codex") != 0 || board.ProviderRank("claude") != 1 {
		t.Fatal("the Usages order changed")
	}
	if NewMagpie().Current() != ClaudeModel {
		t.Fatalf("first choice %s", NewMagpie().Current())
	}
}
