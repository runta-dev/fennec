package wrapped

import (
	"slices"
	"sort"
	"strconv"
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

var modelVendorPrefixes = map[string]bool{
	"claude": true, "gemini": true, "gpt": true, "grok": true,
	"deepseek": true, "qwen": true, "llama": true, "mistral": true,
	"kimi": true, "muse": true, "openai": true, "anthropic": true,
	"google": true, "xai": true, "cursor": true,
}

func isVersionToken(s string) bool {
	return s != "" && s[0] >= '0' && s[0] <= '9'
}

// ShortModelLabel returns a deterministic compact label for tight chart bars
// by dropping a leading vendor word while keeping the distinctive model word
// and version (e.g. "Claude Fable 5.2" -> "Fable 5.2", "Gemini 4 Neon" ->
// "Neon 4", "GPT 6 Astra" -> "Astra 6", "Claude 3.5 Sonnet" -> "Sonnet 3.5").
// Names where dropping the vendor leaves only a version (like "GPT 5.3" or
// "Grok 4.7") keep their full ModelLabel.
func ShortModelLabel(id string) string {
	label := ModelLabel(id)
	parts := strings.Fields(label)
	if len(parts) <= 1 {
		return label
	}
	if !modelVendorPrefixes[strings.ToLower(parts[0])] {
		if len(parts) >= 3 && isVersionToken(parts[1]) {
			return parts[0] + " " + parts[1]
		}
		return label
	}
	var words, versions []string
	for _, p := range parts[1:] {
		if isVersionToken(p) {
			versions = append(versions, p)
		} else {
			words = append(words, p)
		}
	}
	if len(words) == 0 {
		return label
	}
	if len(versions) > 0 {
		return words[0] + " " + versions[0]
	}
	return strings.Join(words, " ")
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

// isNonUserModel reports internal background reviewer model IDs (such as
// Codex's Guardian approval reviewer, "codex-auto-review") where no underlying
// model ID is recorded in local logs. They are excluded from model rankings,
// splits, and timelines while their tokens remain in session and token totals.
func isNonUserModel(model string) bool { return modelName(model) == "codex-auto-review" }

func hasNamedModel(counts map[string]float64) bool {
	for model, n := range counts {
		if n > 0 && model != "unknown" {
			return true
		}
	}
	return false
}

// agentModelProfile returns one agent's per-month and year model volumes using
// a single measure across all model cards: tokens where per-model tokens are
// recorded (excluding non-user reviewer models), else turns/replies/sessions.
func agentModelProfile(s Stats) (byMonth map[string]map[string]float64, year map[string]float64, per string) {
	if slices.Contains(s.Unavailable, "models") {
		return nil, nil, ""
	}
	if len(s.TokensByMonth) > 0 {
		tm := map[string]map[string]float64{}
		ty := map[string]float64{}
		for month, counts := range s.TokensByMonth {
			for model, n := range counts {
				if n <= 0 || isNonUserModel(model) {
					continue
				}
				if tm[month] == nil {
					tm[month] = map[string]float64{}
				}
				tm[month][model] += float64(n)
				ty[model] += float64(n)
			}
		}
		if len(ty) > 0 && (hasNamedModel(ty) || s.Models == nil) {
			return tm, ty, "tokens"
		}
	}
	if len(s.TokensByModel) > 0 {
		ty := map[string]float64{}
		for model, t := range s.TokensByModel {
			if t.Total <= 0 || isNonUserModel(model) {
				continue
			}
			ty[model] += float64(t.Total)
		}
		if len(ty) > 0 && (hasNamedModel(ty) || s.Models == nil) {
			return distributeTokensByMonth(ty, s.Models), ty, "tokens"
		}
	}
	if s.Models == nil {
		return nil, nil, ""
	}
	um := map[string]map[string]float64{}
	for month, counts := range s.Models.ByMonth {
		for model, n := range counts {
			if n <= 0 || isNonUserModel(model) {
				continue
			}
			if um[month] == nil {
				um[month] = map[string]float64{}
			}
			um[month][model] += float64(n)
		}
	}
	uy := map[string]float64{}
	for model, n := range s.Models.ByModel {
		if n <= 0 || isNonUserModel(model) {
			continue
		}
		uy[model] += float64(n)
	}
	if len(uy) == 0 {
		for _, counts := range um {
			for model, n := range counts {
				uy[model] += n
			}
		}
	}
	if len(uy) == 0 {
		return nil, nil, ""
	}
	if len(um) == 0 {
		um = nil
	}
	per = map[string]string{"turn": "turns", "reply": "replies", "session": "sessions"}[s.Models.CountedPer]
	if per == "" {
		per = "uses"
	}
	return um, uy, per
}

// distributeTokensByMonth allocates an agent's year-level per-model tokens
// across months using its Models.ByMonth use shares when TokensByMonth is
// absent (such as older exports). Each model's year tokens split across the
// months where that model was used; if a token model has no monthly uses, it
// splits by the agent's overall monthly use shares so summing across months
// reproduces year tokens exactly.
func distributeTokensByMonth(ty map[string]float64, ms *ModelStats) map[string]map[string]float64 {
	if ms == nil || len(ms.ByMonth) == 0 {
		return nil
	}
	perModelMonth := map[string]map[string]float64{}
	perModelTotal := map[string]float64{}
	monthTotal := map[string]float64{}
	var overallTotal float64
	for month, counts := range ms.ByMonth {
		for model, n := range counts {
			if n <= 0 || isNonUserModel(model) {
				continue
			}
			v := float64(n)
			if perModelMonth[model] == nil {
				perModelMonth[model] = map[string]float64{}
			}
			perModelMonth[model][month] += v
			perModelTotal[model] += v
			monthTotal[month] += v
			overallTotal += v
		}
	}
	if overallTotal == 0 {
		return nil
	}
	tm := map[string]map[string]float64{}
	for model, tok := range ty {
		if tok <= 0 {
			continue
		}
		if tot := perModelTotal[model]; tot > 0 {
			for month, n := range perModelMonth[model] {
				if tm[month] == nil {
					tm[month] = map[string]float64{}
				}
				tm[month][model] += tok * n / tot
			}
		} else {
			for month, n := range monthTotal {
				if tm[month] == nil {
					tm[month] = map[string]float64{}
				}
				tm[month][model] += tok * n / overallTotal
			}
		}
	}
	if len(tm) == 0 {
		return nil
	}
	return tm
}

type modelRollupData struct {
	yearScores  map[string]float64
	monthScores map[string]map[string]float64
	distinct    map[string]bool
	found       bool
}

// agentModelWeight returns an agent's activity weight for cross-agent model
// rollups. It uses real recorded activity (messages -> sessions -> model uses
// -> native volume) and never collapses to equal weight 1 when messages are
// absent.
func agentModelWeight(s Stats, yearTotal float64) float64 {
	if s.MessagesFromMe > 0 {
		return float64(s.MessagesFromMe)
	}
	if s.Sessions > 0 {
		return float64(s.Sessions)
	}
	if s.Models != nil {
		var uses int
		for model, n := range s.Models.ByModel {
			if n > 0 && !isNonUserModel(model) {
				uses += n
			}
		}
		if uses > 0 {
			return float64(uses)
		}
		if s.Models.Uses > 0 {
			return float64(s.Models.Uses)
		}
	}
	return yearTotal
}

// modelRollup computes cross-agent model scores once for the year headline,
// model rank, and monthly/quarterly breakdown. When at least one agent has
// modelAgentMinDays of model records, shorter-lived agents are excluded so
// Card 05 and Card 06 agree on who counts. Each included agent's activity
// weight is allocated across its (month, model) volumes in proportion to its
// year total in its native measure (tokens when available, else uses), so
// summing monthScores across all months equals yearScores.
func modelRollup(r Report) modelRollupData {
	out := modelRollupData{
		yearScores:  map[string]float64{},
		monthScores: map[string]map[string]float64{},
		distinct:    map[string]bool{},
	}
	hasQualified := false
	eachAgent(r, func(_ string, s Stats) {
		_, year, _ := agentModelProfile(s)
		var total float64
		for _, n := range year {
			total += n
		}
		if total > 0 && modelDays(s) >= modelAgentMinDays {
			hasQualified = true
		}
	})
	eachAgent(r, func(_ string, s Stats) {
		byMonth, year, _ := agentModelProfile(s)
		var total float64
		for _, n := range year {
			total += n
		}
		if total == 0 {
			return
		}
		if hasQualified && modelDays(s) < modelAgentMinDays {
			return
		}
		out.found = true
		weight := agentModelWeight(s, total)
		for model, n := range year {
			out.yearScores[model] += weight * n / total
			if !isAuto(model) && !isNonUserModel(model) {
				out.distinct[model] = true
			}
		}
		for month, counts := range byMonth {
			if out.monthScores[month] == nil {
				out.monthScores[month] = map[string]float64{}
			}
			for model, n := range counts {
				out.monthScores[month][model] += weight * n / total
			}
		}
		if s.Models != nil {
			for model, n := range s.Models.ByModel {
				if n > 0 && !isAuto(model) && !isNonUserModel(model) {
					out.distinct[model] = true
				}
			}
		}
		for model, tok := range s.TokensByModel {
			if tok.Total > 0 && !isAuto(model) && !isNonUserModel(model) {
				out.distinct[model] = true
			}
		}
	})
	return out
}

func rankScores(score map[string]float64, distinct map[string]bool) []string {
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
	return models
}

// agentModels splits one agent's records by model.
func agentModels(agent string, s Stats) (AgentModels, map[string]float64, bool) {
	_, counts, per := agentModelProfile(s)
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
		if i >= MaxModelRows || round1(shares[model]*100) == 0 {
			rest += shares[model]
			continue
		}
		a.Split = append(a.Split, ModelShare{model, ModelLabel(model), round1(shares[model] * 100)})
	}
	if round1(rest*100) > 0 {
		a.Split = append(a.Split, ModelShare{"others", "Others", round1(rest * 100)})
	}
	return a, shares, true
}

// modelsCard shows which models answered: the most-used model, how many there
// were, and each agent's split. The most-used model weighs each agent's split by
// the messages the person sent it, so the agent they talk to most counts
// most; a tie goes to the name first in sort order. Agents whose local
// records hold no model are named in the footnote, never guessed.
// rankedModels is named models in year-score order, Auto excluded. Both
// model cards use this order so a model keeps the same color.
func rankedModels(r Report) []string {
	rollup := modelRollup(r)
	return rankScores(rollup.yearScores, rollup.distinct)
}

func modelsCard(r Report) (Card, bool) {
	rollup := modelRollup(r)
	if !rollup.found {
		return Card{}, false
	}
	mostUsed := topScore(rollup.yearScores)
	if mostUsed == "" {
		mostUsed = "default"
	}
	n := len(rollup.distinct)
	tried := "You stuck with 1 model all year."
	if n > 1 {
		tried = "You tried " + grouped(n) + " models this year."
	}
	foot := "Split by tokens where the logs count them per model, else by turns, replies or sessions. Approximate, since each agent logs and keeps history differently."
	grain, periods, claudeNote := modelTimeFromRollup(r, rollup)
	if claudeNote {
		foot += " " + ClaudeCleanupNote
	}
	models := rankScores(rollup.yearScores, rollup.distinct)
	vars := map[string]any{"most_used": mostUsed, "models": models, "ranked_models": models}
	if grain != TimeGrainYear && len(periods) > 0 {
		vars["time_grain"] = grain
		vars["time_periods"] = periods
		vars["time_headline"] = shiftHeadline(periods)
	}
	return Card{ID: "models", Speaker: "crew", TemplateID: "models_v1", Lines: []string{"Your most-used model", ModelLabel(mostUsed), tried},
		Footnote: foot, Vars: vars}, true
}

// modelUsedMin is the within-agent percent at or above which a named
// model counts as used for the style line. Auto and Others are ignored.
const modelUsedMin = 30

// modelAgentMinDays is how many distinct days of model records an agent
// needs to count toward the by-agent hero and style.
const modelAgentMinDays = 3

// Persona names and one-line descriptions for the by-agent card.
const (
	PuristName     = "The Purist"
	PuristLine     = "one agent, one model, no distractions."
	DeepDiverName  = "The Deep Diver"
	DeepDiverLine  = "one agent, every model explored."
	MatchmakerName = "The Matchmaker"
	MatchmakerLine = "the right model for every agent."
	AllRounderName = "The All-Rounder"
	AllRounderLine = "every agent, every model."
)

// usedModels is how many named models reach modelUsedMin inside one agent.
func usedModels(a AgentModels) int {
	n := 0
	for _, sh := range a.Split {
		if sh.Model != "others" && !isAuto(sh.Model) && sh.Percent >= modelUsedMin {
			n++
		}
	}
	return n
}

// agentPersona is the by-agent headline and line. An agent is loyal when
// exactly one named model is used (>= modelUsedMin); otherwise they are
// an explorer. For multiple agents, All-Rounder requires more than half of
// counted agents to be explorers; otherwise, including exactly half, it is
// Matchmaker.
func agentPersona(rows []AgentModels) (name, line string) {
	if len(rows) == 0 {
		return "", ""
	}
	explorers := 0
	for _, a := range rows {
		if usedModels(a) != 1 {
			explorers++
		}
	}
	switch {
	case len(rows) == 1 && explorers == 0:
		return PuristName, PuristLine
	case len(rows) == 1:
		return DeepDiverName, DeepDiverLine
	case explorers*2 > len(rows):
		return AllRounderName, AllRounderLine
	default:
		return MatchmakerName, MatchmakerLine
	}
}

// countLine is the by-agent KPI: how many counted agents, and how many
// distinct named models they used. Auto is not a model.
func countLine(agents, models int) string {
	a, m := "agents", "models"
	if agents == 1 {
		a = "agent"
	}
	if models == 1 {
		m = "model"
	}
	return strconv.Itoa(agents) + " " + a + " · " + strconv.Itoa(models) + " " + m
}

func agentDisplayName(id string) string {
	if name := displayNames[id]; name != "" {
		return name
	}
	return id
}

func modelDays(s Stats) int {
	if s.Models == nil {
		return 0
	}
	return s.Models.Days
}

// modelsByAgentCard lists each counted agent's models. An agent counts
// only with model records on at least three distinct days. The hero is
// the style persona; the KPI counts those agents and all of their named
// models. Style uses the thirty-percent rule. Agents with no model
// records, or too few days, are named in the footnote, never guessed.
func modelsByAgentCard(r Report) (Card, bool) {
	var rows []AgentModels
	var missing, short []string
	distinct := map[string]bool{}
	eachAgent(r, func(agent string, s Stats) {
		a, _, has := agentModels(agent, s)
		if !has || slices.Contains(s.Unavailable, "models") {
			missing = append(missing, agentDisplayName(agent))
			return
		}
		if len(a.Split) == 0 {
			return
		}
		if modelDays(s) < modelAgentMinDays {
			short = append(short, agentDisplayName(agent))
			return
		}
		rows = append(rows, a)
		if s.Models != nil {
			for model, n := range s.Models.ByModel {
				if n > 0 && !isAuto(model) && !isNonUserModel(model) {
					distinct[model] = true
				}
			}
		}
		for model, tok := range s.TokensByModel {
			if !isAuto(model) && !isNonUserModel(model) && tok.Total > 0 {
				distinct[model] = true
			}
		}
	})
	if len(rows) == 0 {
		return Card{}, false
	}
	foot := "Each figure is within that agent."
	if len(missing) > 0 {
		foot += " No model records: " + joinAnd(missing) + "."
	}
	name, line := agentPersona(rows)
	return Card{ID: "models_by_agent", Speaker: "crew", TemplateID: "models_by_agent_v1",
		Lines:    []string{name, line, countLine(len(rows), len(distinct))},
		Footnote: foot,
		Vars:     map[string]any{"rows": rows, "unavailable": missing, "short": short, "short_note": shortNote(short), "agents": len(rows), "model_count": len(distinct), "ranked_models": rankedModels(r), "style": name}}, true
}

// shortNote is the muted line under the by-agent KPI, naming agents left
// out because they have fewer than three days of model records.
func shortNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return joinAnd(names) + " not counted: fewer than three days of records"
}
