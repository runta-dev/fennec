package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The order of the models the projects' assistant (the owner agent) runs on
// (FEN-650). It is one setting for every project, kept on the cloud
// computer (model-order.json, not replicated: the owner agents and Magpie
// run there), and set in the desktop's and iOS's global Settings by
// dragging the list.
//
// The list is one model per provider, read from Magpie's model list (so it
// holds only what can be routed now), and the order is kept by provider:
// the person orders "Claude Code, Codex, Cursor", not model ids. A provider
// that was never ordered (signed in later) comes after the ordered ones, by
// DefaultModelOrder, then as Magpie lists it. The owner agent takes the
// first model whose provider's allowance isn't tight and that works
// (agents/owner/model.go); the Usages tab lists accounts in the same order.

// DefaultModelOrder is the order before the person sets one: Claude, then
// Codex (#944, after FEN-485's response-time benchmark).
var DefaultModelOrder = []string{"claude", "codex"}

// PreferredModels is the model taken for a provider that has more than one:
// the one the owner agent was measured and tuned on (FEN-485). Any other
// provider runs on the first model Magpie lists for it (its newest).
var PreferredModels = map[string]string{
	"claude": "claude/claude-opus-5-5",
	"codex":  "codex/gpt-6-astra",
}

// MagpieModel is one entry of Magpie's /v1/models.
type MagpieModel struct {
	ID    string `json:"id"`
	Name  string `json:"display_name"`
	Label string `json:"magpie_label"`
	// ToolCall is false when Magpie says the model can't call tools (the
	// owner agent works through tools); nil when it doesn't say.
	ToolCall *bool `json:"tool_call,omitempty"`
}

// Provider is the provider part of a Magpie model id: "codex" of
// "codex/gpt-6-astra".
func (m MagpieModel) Provider() string {
	p, _, _ := strings.Cut(m.ID, "/")
	return p
}

// providerName is the provider as Magpie labels it: "Claude Code" of
// "Claude Opus 5.5 · Claude Code"; the id when there is no label.
func (m MagpieModel) providerName() string {
	if _, after, ok := strings.Cut(m.Label, " · "); ok && strings.TrimSpace(after) != "" {
		return strings.TrimSpace(after)
	}
	return m.Provider()
}

// routingGroup is a Magpie entry that isn't one provider's model but a
// group routing over several (group/never-stuck, auto/claude-opus-5-5).
func (m MagpieModel) routingGroup() bool {
	return strings.HasSuffix(m.Label, "routing group") || m.Provider() == "group" || m.Provider() == "auto"
}

// ModelOption is one row of the list: a provider and the model it runs.
type ModelOption struct {
	Provider     string `json:"provider"`
	ProviderName string `json:"provider_name"`
	Model        string `json:"model"`
	ModelName    string `json:"model_name"`
}

// ModelOptions is one model per provider of Magpie's list, in the order
// Magpie lists the providers. Routing groups, entries without a label (not
// a route Magpie serves) and models that can't call tools are left out.
func ModelOptions(list []MagpieModel) []ModelOption {
	var out []ModelOption
	at := map[string]int{}
	for _, m := range list {
		p := m.Provider()
		if p == "" || m.ID == p || m.Label == "" || m.routingGroup() || m.ToolCall != nil && !*m.ToolCall {
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		o := ModelOption{Provider: p, ProviderName: m.providerName(), Model: m.ID, ModelName: name}
		i, seen := at[p]
		switch {
		case !seen:
			at[p] = len(out)
			out = append(out, o)
		case PreferredModels[p] == m.ID:
			out[i] = o
		}
	}
	return out
}

// OrderModels sorts options by order (providers), then DefaultModelOrder,
// then as they came.
func OrderModels(options []ModelOption, order []string) []ModelOption {
	out := slices.Clone(options)
	slices.SortStableFunc(out, func(a, b ModelOption) int {
		return ModelRank(order, a.Provider) - ModelRank(order, b.Provider)
	})
	return out
}

// ModelRank is a provider's place in the effective order: its index in
// order, else after all of order by DefaultModelOrder, else last (equal, so
// a stable sort keeps Magpie's order among them).
func ModelRank(order []string, provider string) int {
	if i := slices.IndexFunc(order, func(p string) bool { return strings.EqualFold(p, provider) }); i >= 0 {
		return i
	}
	if i := slices.IndexFunc(DefaultModelOrder, func(p string) bool { return strings.EqualFold(p, provider) }); i >= 0 {
		return len(order) + i
	}
	return len(order) + len(DefaultModelOrder)
}

// ---------- the setting ----------

type modelOrderFile struct {
	Providers []string  `json:"providers"`
	UpdatedAt time.Time `json:"updated_at"`
}

var providerID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

func (s Store) modelOrderPath() string { return filepath.Join(s.root(), "model-order.json") }

// ModelOrder is the providers in the order the person set; nil when they
// never set one (DefaultModelOrder applies).
func (s Store) ModelOrder() []string {
	var f modelOrderFile
	if readJSON(s.modelOrderPath(), &f) != nil {
		return nil
	}
	return f.Providers
}

// SetModelOrder records the providers' order. Unknown-looking ids are
// refused, repeats dropped.
func (s Store) SetModelOrder(providers []string) error {
	if len(providers) == 0 || len(providers) > 64 {
		return ErrInvalid
	}
	var clean []string
	for _, p := range providers {
		p = strings.ToLower(strings.TrimSpace(p))
		if !providerID.MatchString(p) {
			return ErrInvalid
		}
		if !slices.Contains(clean, p) {
			clean = append(clean, p)
		}
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return writeJSON(s.modelOrderPath(), modelOrderFile{Providers: clean, UpdatedAt: s.now().UTC()})
}

// ModelInUse is the model the owner agents' last run took, written by the
// thread service (where they run) for the Settings list to show.
type ModelInUse struct {
	Model string `json:"model"`
	// Why is the choice's reason, as the owner agent logs it.
	Why string    `json:"why,omitempty"`
	At  time.Time `json:"at"`
}

func (s Store) modelInUsePath() string { return filepath.Join(s.root(), "model-in-use.json") }

// ModelInUse is the last model the owner agents ran on; zero before any.
func (s Store) ModelInUse() ModelInUse {
	var m ModelInUse
	_ = readJSON(s.modelInUsePath(), &m)
	return m
}

var modelInUseMu sync.Mutex

// SetModelInUse records the model a run took, when it differs from the one
// recorded (a run doesn't write a file each time).
func (s Store) SetModelInUse(model, why string) error {
	modelInUseMu.Lock()
	defer modelInUseMu.Unlock()
	if model == "" || s.ModelInUse().Model == model {
		return nil
	}
	return writeJSON(s.modelInUsePath(), ModelInUse{Model: model, Why: why, At: s.now().UTC()})
}

// ---------- what Settings shows ----------

// ModelOrderView is the Settings list: the models in their order, which
// one is in use, and whether the person set the order.
type ModelOrderView struct {
	Models []ModelOption `json:"models"`
	// InUse is the model the last run took ("" before any); it may be one
	// no longer listed.
	InUse ModelInUse `json:"in_use"`
	// Custom is true once the person set an order.
	Custom bool `json:"custom"`
	// Error is why Magpie's list couldn't be read; Models are then the
	// last list read (none before the first).
	Error string `json:"error,omitempty"`
}

// ModelOrderView reads Magpie's list (cached for a minute) and orders it.
func (s Store) ModelOrderView(ctx context.Context) ModelOrderView {
	list, err := magpieModels.read(ctx)
	order := s.ModelOrder()
	v := ModelOrderView{Models: OrderModels(ModelOptions(list), order), InUse: s.ModelInUse(), Custom: order != nil}
	if v.Models == nil {
		v.Models = []ModelOption{}
	}
	if err != nil {
		v.Error = err.Error()
	}
	return v
}

// modelsURL is the local Magpie's model list, like usageURL a constant on
// loopback.
const modelsURL = "http://127.0.0.1:3425/v1/models"

type modelListReader struct {
	url    string
	client *http.Client
	mu     sync.Mutex
	at     time.Time
	last   []MagpieModel
}

var magpieModels = &modelListReader{url: modelsURL, client: &http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{
		Proxy:       nil,
		DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}}

// read is Magpie's list, read again when older than a minute; on a failed
// read, the last list with the error.
func (r *modelListReader) read(ctx context.Context) ([]MagpieModel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.at.IsZero() && time.Since(r.at) < time.Minute {
		return r.last, nil
	}
	list, err := r.fetch(ctx)
	if err != nil {
		return r.last, err
	}
	r.last, r.at = list, time.Now()
	return list, nil
}

func (r *modelListReader) fetch(ctx context.Context) ([]MagpieModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer magpie")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("magpie models: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("magpie models: %s", resp.Status)
	}
	var body struct {
		Data []MagpieModel `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("magpie models: %w", err)
	}
	if body.Data == nil {
		return nil, errors.New("magpie models: empty answer")
	}
	return body.Data, nil
}
