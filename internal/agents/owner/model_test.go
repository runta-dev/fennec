package owner

import (
	"context"
	"net/http"
	"slices"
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
		if got := chooseModel(models, nil, c.state, c.u, now); got.Model != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, got.Model, got.Why, c.want)
		}
	}
	// One account with room is enough: Magpie spreads calls over them.
	u := quotaOf(now, map[string]float64{"claude": 95, "codex": 10})
	u.Providers = append(u.Providers, UsageProvider{Provider: "claude", Windows: []UsageWindow{{Name: "7 days", Used: 2}}})
	if got := chooseModel(models, nil, ok, u, now); got.Model != ClaudeModel {
		t.Errorf("a second claude account with room: %s", got.Model)
	}
}

func TestQuotaLevelIndependentOfOwnersProvider(t *testing.T) {
	now := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	u := quotaOf(now, map[string]float64{"codex": 2, "claude": 93})
	if got := u.Level(now); got != QuotaPlenty {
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
	s.PostMain(p.ID, "jordanlee", "Which model are you?", false)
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
		if m := c.Messages[len(c.Messages)-1]; m.Agent && !c.Working && c.InFlight == nil {
			return m.Body, m.Model
		}
		return "", ""
	}
	s.PostMain(p.ID, "jordanlee", "Which model are you?", false)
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
	s.PostMain(p.ID, "jordanlee", "And now?", false)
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
	s.PostMain(p.ID, "jordanlee", "Still there?", false)
	waitFor(t, 5*time.Second, func() bool { return len(f.calls()) > n+1 })
	if got := f.calls()[n].Model; got != CodexModel {
		t.Fatalf("next run on %s", got)
	}
}

// FEN-650: before the person sets an order it is Claude, then Codex (#944);
// their order wins, and providers they never ordered come after.
func TestModelOrderFromSettings(t *testing.T) {
	models := []string{"zai/glm-5.3", CodexModel, "cursor/x", ClaudeModel}
	if got := orderedModels(models, nil); !slices.Equal(got, []string{ClaudeModel, CodexModel, "zai/glm-5.3", "cursor/x"}) {
		t.Fatalf("default order %v", got)
	}
	if got := orderedModels(models, []string{"cursor", "codex"}); !slices.Equal(got, []string{"cursor/x", CodexModel, ClaudeModel, "zai/glm-5.3"}) {
		t.Fatalf("set order %v", got)
	}
	if NewMagpie().Current() != ClaudeModel {
		t.Fatalf("first choice %s", NewMagpie().Current())
	}
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	ok := func(string) modelState { return modelState{} }
	order := []string{"codex", "claude"}
	if got := chooseModel(models, order, ok, nil, now); got.Model != CodexModel {
		t.Fatalf("codex first: %s", got.Model)
	}
	if got := chooseModel(models, order, ok, quotaOf(now, map[string]float64{"codex": 95, "claude": 10}), now); got.Model != ClaudeModel {
		t.Fatalf("codex tight: %s (%s)", got.Model, got.Why)
	}
	if got := chooseModel(models, order, func(m string) modelState { return modelState{down: m == CodexModel} }, nil, now); got.Model != ClaudeModel {
		t.Fatalf("codex failed: %s", got.Model)
	}
}

// FEN-650 end to end: Magpie's list gives one model per provider (Opus for
// Claude, Astra for Codex, the first listed for the others; no routing
// groups); a run follows the order saved on the board, the next run picks
// up a new order, and the model in use is recorded for Settings.
func TestRunFollowsTheSavedModelOrder(t *testing.T) {
	s, p := setup(t)
	s.Now = nil
	f := newFakeMagpie(t)
	f.listed = []string{"group/never-stuck", "codex/gpt-6.2-sol", CodexModel, "cursor/auto-smart", "cursor/grok-4.7", "claude/claude-fable-5-2", ClaudeModel}
	f.answer = func(r *http.Request, q fakeRequest) map[string]any {
		if q.Messages[len(q.Messages)-1]["role"] == "user" {
			return toolAnswer([2]string{"post", `{"text":"on ` + q.Model + `"}`})
		}
		return textAnswer("done")
	}
	m := f.magpie()
	m.models = OwnerModels
	if err := s.SetModelOrder([]string{"cursor", "codex"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runOwner(t, ctx, Runner{Store: s, Magpie: m, Agenda: AgendaConfig{Off: true}})
	reply := func() string {
		c, _ := s.Main(p.ID)
		if m := c.Messages[len(c.Messages)-1]; m.Agent && !c.Working && c.InFlight == nil {
			return m.Model
		}
		return ""
	}
	s.PostMain(p.ID, "jordanlee", "Which model are you?", false)
	waitFor(t, 5*time.Second, func() bool { return reply() != "" })
	if got := reply(); got != "cursor/auto-smart" {
		t.Fatalf("first run on %q, want cursor's first listed model", got)
	}
	if got := s.ModelInUse().Model; got != "cursor/auto-smart" {
		t.Fatalf("in use recorded %q", got)
	}
	if got := m.candidates(); !slices.Equal(got, []string{CodexModel, "cursor/auto-smart", ClaudeModel}) {
		t.Fatalf("candidates %v", got)
	}

	if err := s.SetModelOrder([]string{"claude", "cursor", "codex"}); err != nil {
		t.Fatal(err)
	}
	s.PostMain(p.ID, "jordanlee", "And now?", false)
	waitFor(t, 5*time.Second, func() bool { return reply() == ClaudeModel })
	waitFor(t, 2*time.Second, func() bool { return s.ModelInUse().Model == ClaudeModel })
}
