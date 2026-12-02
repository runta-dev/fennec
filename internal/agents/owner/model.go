package owner

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"fennec/internal/board"
)

// Which model the owner agent runs on (FEN-485, FEN-650). The owner agent
// may run on one model per provider Magpie routes (board.ModelOptions: Opus
// 5.5 for Claude, GPT-6-Astra for Codex, the newest listed for any other)
// and takes them in the order the person sets in Settings (board
// ModelOrder; before they set one board.DefaultModelOrder: Claude, then
// Codex, #944). A run takes the first model that
//
//   - Magpie lists (it can route it now),
//   - did not just fail (a call refused or erroring: passed over for
//     modelDownFor), and
//   - whose provider's allowance isn't tight (every readable account of it
//     tight, by windowLevel; no reading counts as not tight).
//
// When every model is tight, it takes the first one Magpie lists that did
// not just fail: the person's messages are still answered. A conversation
// stays on the model it began on (its cache is that model's); a turn whose
// model is no longer the choice starts fresh on the new one. A run whose
// first call fails before anything was done starts again on the next model
// (Runner.answer). Everything still goes through Magpie (magpie.go).

// The models the owner agent was measured and tuned on (FEN-485).
var (
	CodexModel  = board.PreferredModels["codex"]
	ClaudeModel = board.PreferredModels["claude"]
)

// OwnerModels are the models a run may take before Magpie's list is read
// (afterwards the list gives them, board.ModelOptions); their order comes
// from the setting, not from this list.
var OwnerModels = []string{ClaudeModel, CodexModel}

// modelDownFor is how long a model whose call failed is passed over.
var modelDownFor = 15 * time.Minute

// providerOf is a Magpie model id's provider: "codex" of "codex/gpt-6-astra".
func providerOf(model string) string {
	p, _, _ := strings.Cut(model, "/")
	return p
}

// orderedModels are models in the person's order (providers; nil is
// board.DefaultModelOrder), the others after them as they came.
func orderedModels(models, order []string) []string {
	out := slices.Clone(models)
	slices.SortStableFunc(out, func(a, b string) int {
		return board.ModelRank(order, providerOf(a)) - board.ModelRank(order, providerOf(b))
	})
	return out
}

// providerTight reports whether a provider has readable accounts and every
// one of them is tight: Magpie spreads a provider's calls over its
// accounts, so one with room is enough.
func (u *Usage) providerTight(provider string, now time.Time) bool {
	if u == nil {
		return false
	}
	seen := false
	for _, p := range u.Providers {
		if !strings.EqualFold(p.Provider, provider) {
			continue
		}
		l := providerLevel(p, now)
		if l == "" {
			continue
		}
		seen = true
		if l != QuotaTight {
			return false
		}
	}
	return seen
}

// modelState is what the choice knows of a model besides the quota.
type modelState struct {
	// unlisted: Magpie's model list, once read, doesn't name it.
	unlisted bool
	// down: a call on it failed less than modelDownFor ago.
	down bool
}

// modelChoice is the model a run takes, and why (for the log).
type modelChoice struct {
	Model string
	Why   string
}

// chooseModel picks among models (in any order) by the rules above, in
// order (the providers as the person ordered them).
func chooseModel(models, order []string, state func(string) modelState, u *Usage, now time.Time) modelChoice {
	ordered := orderedModels(models, order)
	if len(ordered) == 0 {
		return modelChoice{}
	}
	var passed []string
	for _, m := range ordered {
		s := state(m)
		switch {
		case s.unlisted:
			passed = append(passed, m+" not listed by Magpie")
		case s.down:
			passed = append(passed, m+" failed lately")
		case u.providerTight(providerOf(m), now):
			passed = append(passed, providerOf(m)+" allowance tight")
		default:
			why := "first in the model order"
			if len(passed) > 0 {
				why = strings.Join(passed, "; ")
			}
			return modelChoice{Model: m, Why: why}
		}
	}
	// Nothing with room: answer anyway, on the first one that works.
	for _, m := range ordered {
		if s := state(m); !s.unlisted && !s.down {
			return modelChoice{Model: m, Why: "every provider is tight (" + strings.Join(passed, "; ") + ")"}
		}
	}
	for _, m := range ordered {
		if !state(m).unlisted {
			return modelChoice{Model: m, Why: "every model failed lately (" + strings.Join(passed, "; ") + ")"}
		}
	}
	return modelChoice{Model: ordered[0], Why: "Magpie lists none of them"}
}

// modelLine tells the agent which model it is, so it can say so when the
// person asks; it is part of the system prompt, which a conversation keeps
// on one model.
func modelLine(name, id string) string {
	if name == "" || name == id {
		return fmt.Sprintf("\n\nYou run on the model %s, through Magpie.", id)
	}
	return fmt.Sprintf("\n\nYou run on the model %s (%s), through Magpie.", name, id)
}

// noteModel records the model a run took for Settings to show (FEN-650).
// Only a change is written (one small file), so a run on the same model as
// the last one doesn't touch the disk.
func (r Runner) noteModel(c modelChoice) {
	if r.Store == nil || c.Model == "" || r.Magpie == nil {
		return
	}
	if prev := r.Magpie.noted.Swap(&c.Model); prev != nil && *prev == c.Model {
		return
	}
	if err := r.Store.SetModelInUse(c.Model, c.Why); err != nil {
		log.Printf("owner agent: recording the model in use: %v", err)
	}
}
