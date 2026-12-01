package wrapped

import (
	"slices"
	"sort"
	"strings"
	"unicode"
)

// ModelLabel is a model ID as a person says it: "gpt-5.6-sol" is
// "GPT 5.6 Sol", "claude-opus-4-5-20251101" is "Claude Opus 4.5" (date
// suffixes dropped, version parts joined with dots) and Cursor's
// "default" is "Auto".
func ModelLabel(id string) string {
	switch id {
	case "", "default", "auto":
		return "Auto"
	}
	parts := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' || r == ' ' })
	allDigits := func(s string) bool {
		return s != "" && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsDigit(r) }) < 0
	}
	if n := len(parts); n > 1 && allDigits(parts[n-1]) && len(parts[n-1]) >= 6 {
		parts = parts[:n-1]
	}
	var out []string
	for i, p := range parts {
		if i > 0 && allDigits(p) && len(p) <= 2 && allDigits(strings.ReplaceAll(out[len(out)-1], ".", "")) {
			out[len(out)-1] += "." + p
			continue
		}
		switch {
		case p == "gpt":
			p = "GPT"
		case strings.HasPrefix(p, "gpt"):
			p = "GPT" + p[3:]
		default:
			p = strings.ToUpper(p[:1]) + p[1:]
		}
		out = append(out, p)
	}
	return strings.Join(out, " ")
}

// ModelShare is one model's share of an agent's records.
type ModelShare struct {
	Model   string  `json:"model"`
	Label   string  `json:"label"`
	Percent float64 `json:"percent"`
}

// AgentModels is one agent's split: by tokens when its logs count tokens
// per model, else by its model uses (Per is "tokens", "turns", "replies"
// or "sessions").
type AgentModels struct {
	Agent string       `json:"agent"`
	Per   string       `json:"per"`
	Split []ModelShare `json:"split"`
}

// MaxModelRows is how many models an agent's split names; the rest are
// "Others".
const MaxModelRows = 4

// isAuto is a router name, not a model, so it is never the most-used model.
func isAuto(model string) bool { return model == "default" || model == "auto" }

// agentModels splits one agent's records by model.
func agentModels(agent string, s Stats) (AgentModels, map[string]float64, bool) {
	counts := map[string]float64{}
	per := ""
	for model, t := range s.TokensByModel {
		if t.Total > 0 {
			counts[model] += float64(t.Total)
			per = "tokens"
		}
	}
	if per == "" && s.Models != nil {
		for model, n := range s.Models.ByModel {
			if n > 0 {
				counts[model] += float64(n)
			}
		}
		per = map[string]string{"turn": "turns", "reply": "replies", "session": "sessions"}[s.Models.CountedPer]
		if per == "" {
			per = "uses"
		}
	}
	var total float64
	for _, n := range counts {
		total += n
	}
	if total == 0 {
		return AgentModels{}, nil, false
	}
	shares := map[string]float64{}
	ids := make([]string, 0, len(counts))
	for model, n := range counts {
		shares[model] = n / total
		ids = append(ids, model)
	}
	sort.Slice(ids, func(i, j int) bool {
		if counts[ids[i]] != counts[ids[j]] {
			return counts[ids[i]] > counts[ids[j]]
		}
		return ids[i] < ids[j]
	})
	a := AgentModels{Agent: agent, Per: per}
	var rest float64
	for i, model := range ids {
		if i >= MaxModelRows {
			rest += shares[model]
			continue
		}
		a.Split = append(a.Split, ModelShare{model, ModelLabel(model), round1(shares[model] * 100)})
	}
	if rest > 0 {
		a.Split = append(a.Split, ModelShare{"others", "Others", round1(rest * 100)})
	}
	return a, shares, true
}

// modelsCard shows which models answered: the most-used model, how many there
// were, and each agent's split. The most-used model weighs each agent's split by
// the messages the person sent it, so the agent they talk to most counts
// most; a tie goes to the name first in sort order. Agents whose local
// records hold no model are named in the footnote, never guessed.
func modelsCard(r Report) (Card, bool) {
	var agents []AgentModels
	var missing, untracked []string
	score := map[string]float64{}
	distinct := map[string]bool{}
	for _, agent := range Agents {
		s, ok := r.Agents[agent]
		if !ok {
			continue
		}
		a, shares, has := agentModels(agent, s)
		if !has || slices.Contains(s.Unavailable, "models") {
			missing, untracked = append(missing, displayNames[agent]), append(untracked, agent)
			continue
		}
		agents = append(agents, a)
		weight := float64(max(s.MessagesFromMe, 1))
		for model, share := range shares {
			if !isAuto(model) {
				score[model] += weight * share
				distinct[model] = true
			}
		}
		if s.Models != nil {
			for model := range s.Models.ByModel {
				if !isAuto(model) {
					distinct[model] = true
				}
			}
		}
	}
	if len(agents) == 0 {
		return Card{}, false
	}
	mostUsed := ""
	for model, v := range score {
		if mostUsed == "" || v > score[mostUsed] || v == score[mostUsed] && model < mostUsed {
			mostUsed = model
		}
	}
	if mostUsed == "" {
		mostUsed = "default"
	}
	n := len(distinct)
	tried := "You stuck with one model all year."
	if n > 1 {
		tried = "You tried " + numberWord(n) + " models this year."
	}
	foot := "Split by tokens where the logs count them per model, else by turns, replies or sessions."
	if len(missing) > 0 {
		foot += " No model records: " + joinAnd(missing) + "."
	}
	models := make([]string, 0, len(distinct))
	for model := range distinct {
		models = append(models, model)
	}
	sort.Slice(models, func(i, j int) bool {
		if score[models[i]] != score[models[j]] {
			return score[models[i]] > score[models[j]]
		}
		return models[i] < models[j]
	})
	return Card{ID: "models", Speaker: "crew", TemplateID: "models_v1", Lines: []string{"Your most-used model", ModelLabel(mostUsed), tried},
		Footnote: foot,
		Vars:     map[string]any{"most_used": mostUsed, "models": models, "agents": agents, "unavailable": missing, "untracked": untracked}}, true
}
