package wrapped

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func findCard(t *testing.T, r Report, id string) Card {
	t.Helper()
	for _, c := range r.Cards {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("card %q not found", id)
	return Card{}
}

func codexTokenLine(when string, input, cached, output int64) string {
	total := input + output
	return codexLine("event_msg", when, fmt.Sprintf(
		`{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"total_tokens":%d}}}`,
		input, cached, output, total))
}

func piReplyLine(id, when, model string, input, output int64) string {
	return fmt.Sprintf(
		`{"type":"message","id":%q,"timestamp":%q,"message":{"role":"assistant","model":%q,"content":[{"type":"text","text":"ok"}],"usage":{"input":%d,"output":%d,"cacheRead":0,"cacheWrite":0}}}`,
		id, at(when), model, input, output)
}

func piUserLine(id, when, text string) string {
	return fmt.Sprintf(
		`{"type":"message","id":%q,"timestamp":%q,"message":{"role":"user","content":[{"type":"text","text":%q}]}}`,
		id, at(when), text)
}

func claudeUsageReply(uuid, msgID, when, model string, input, output int64) string {
	return claudeLine("assistant", uuid, when, fmt.Sprintf(
		`"message":{"id":%q,"model":%q,"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":%d,"output_tokens":%d,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}`,
		msgID, model, input, output))
}

// TestCodexAutoReviewExcludedAndReconciled reproduces the bug where Codex
// Guardian approval-review runs ("codex-auto-review") dominated turn counts in
// every month while consuming a smaller share of tokens, causing the headline
// to pick gpt-6-astra while the monthly stack and loyal subline showed
// Codex Auto Review.
func TestCodexAutoReviewExcludedAndReconciled(t *testing.T) {
	isolateAgentHomes(t)
	home := t.TempDir()
	months := []string{"09", "10", "11", "12"}
	for mi, mo := range months {
		day := fmt.Sprintf("2026-%s-10", mo)
		// User coding rollout: fewer turns, large token volume on gpt-6-astra
		// and smaller share on gpt-5.6-sol.
		var lines []string
		lines = append(lines, codexLine("session_meta", day+" 09:00", fmt.Sprintf(`{"id":"user-%d","cwd":"/work"}`, mi)))
		var cumIn, cumOut int64
		for i := 0; i < 4; i++ {
			ts := fmt.Sprintf("%s %02d:00", day, 9+i)
			lines = append(lines,
				codexLine("turn_context", ts, fmt.Sprintf(`{"model":"gpt-6-astra","turn_id":"u-%d-%d"}`, mi, i)),
				codexUser(ts, "build feature"),
			)
			cumIn += 150000
			cumOut += 25000
			lines = append(lines, codexTokenLine(ts, cumIn, 0, cumOut))
		}
		tsSol := day + " 14:00"
		lines = append(lines,
			codexLine("turn_context", tsSol, fmt.Sprintf(`{"model":"gpt-5.6-sol","turn_id":"sol-%d"}`, mi)),
			codexUser(tsSol, "quick check"),
		)
		cumIn += 130000
		cumOut += 20000
		lines = append(lines, codexTokenLine(tsSol, cumIn, 0, cumOut))
		write(t, filepath.Join(home, ".codex/sessions/2026", mo, "10", fmt.Sprintf("rollout-user-%d.jsonl", mi)), lines...)

		// Guardian auto-review rollout: many short turns (20 per month) with
		// small token volume (~10% of total tokens) under codex-auto-review.
		var glines []string
		glines = append(glines, codexLine("session_meta", day+" 09:05", fmt.Sprintf(
			`{"id":"guardian-%d","source":{"subagent":{"other":"guardian"}},"thread_source":"guardian_review"}`, mi)))
		var gIn, gOut int64
		for i := 0; i < 20; i++ {
			ts := fmt.Sprintf("%s 15:%02d", day, i)
			glines = append(glines,
				codexLine("turn_context", ts, fmt.Sprintf(`{"model":"codex-auto-review","turn_id":"g-%d-%d"}`, mi, i)),
			)
			gIn += 4500
			gOut += 500
			glines = append(glines, codexTokenLine(ts, gIn, 0, gOut))
		}
		write(t, filepath.Join(home, ".codex/sessions/2026", mo, "10", fmt.Sprintf("rollout-guardian-%d.jsonl", mi)), glines...)
	}

	r := Collect(home, Options{Year: 2026, Location: time.UTC})
	codex := r.Agents["codex"]
	// Tokens from auto-review remain in overall token totals.
	wantPerMonth := int64(4*(150000+25000) + (130000 + 20000) + 20*(4500+500))
	if codex.Tokens == nil || codex.Tokens.Total != 4*wantPerMonth {
		t.Fatalf("codex total tokens = %+v, want %d", codex.Tokens, 4*wantPerMonth)
	}
	// codex-auto-review must never appear in ModelStats, Story, Card 05, or Card 06.
	if codex.Models == nil || codex.Models.ByModel["codex-auto-review"] != 0 {
		t.Fatalf("codex-auto-review leaked into ModelStats: %+v", codex.Models)
	}
	for mo, st := range r.Story.Months {
		if st.TopModel != "gpt-6-astra" {
			t.Fatalf("story month %s top_model = %q, want gpt-6-astra", mo, st.TopModel)
		}
	}

	c5 := findCard(t, r, "models")
	if c5.Vars["most_used"] != "gpt-6-astra" || c5.Lines[1] != "GPT 6 Astra" {
		t.Fatalf("card 05 headline = %q / %v, want gpt-6-astra", c5.Lines[1], c5.Vars["most_used"])
	}
	if c5.Vars["time_headline"] != "You stayed loyal: GPT 6 Astra" {
		t.Fatalf("card 05 loyal line = %q", c5.Vars["time_headline"])
	}
	periods := c5.Vars["time_periods"].([]ModelPeriod)
	for _, p := range periods {
		if p.Model != "gpt-6-astra" {
			t.Fatalf("period %s top = %q, want gpt-6-astra", p.Key, p.Model)
		}
		for _, sh := range p.Parts {
			if sh.Model == "codex-auto-review" {
				t.Fatalf("codex-auto-review leaked into period %s parts: %+v", p.Key, p.Parts)
			}
		}
	}
	c6 := findCard(t, r, "models_by_agent")
	rows := c6.Vars["rows"].([]AgentModels)
	if len(rows) != 1 || rows[0].Agent != "codex" || rows[0].Per != "tokens" {
		t.Fatalf("card 06 rows = %+v", rows)
	}
	for _, sh := range rows[0].Split {
		if sh.Model == "codex-auto-review" {
			t.Fatalf("codex-auto-review leaked into card 06: %+v", rows[0].Split)
		}
	}
	if rows[0].Split[0].Model != "gpt-6-astra" || rows[0].Split[0].Percent != 82.4 {
		t.Fatalf("card 06 codex split = %+v", rows[0].Split)
	}
}

// TestMultiAgentModelReconciliation verifies a four-agent setup (Codex with
// heavy auto-review turns, Claude Code with thirty-day history, Cursor IDE
// without token counts, and Pi with tokens): headline == card 05 year top ==
// loyal model, card 05 monthly shares reconcile directly with the per-agent
// data card 06 uses, and every meaningful model stays visible.
func TestMultiAgentModelReconciliation(t *testing.T) {
	isolateAgentHomes(t)
	home := t.TempDir()
	months := []string{"09", "10", "11", "12"}
	cursorKV := map[string]string{}

	for mi, mo := range months {
		// Codex: 4 days per month, 100 messages/month total (400/year).
		// Tokens per month: gpt-6-astra 770k, gpt-5.6-sol 170k, gpt-5.6-mini 60k;
		// plus codex-auto-review 110k tokens across 120 turns (dominates raw turns).
		for d := 0; d < 4; d++ {
			day := fmt.Sprintf("2026-%s-%02d", mo, 5+d*5)
			var lines []string
			lines = append(lines, codexLine("session_meta", day+" 09:00", fmt.Sprintf(`{"id":"cx-%d-%d","cwd":"/repo"}`, mi, d)))
			var cumIn, cumOut int64
			for i := 0; i < 20; i++ {
				ts := fmt.Sprintf("%s 10:%02d", day, i)
				lines = append(lines, codexLine("turn_context", ts, fmt.Sprintf(`{"model":"gpt-6-astra","turn_id":"a-%d-%d-%d"}`, mi, d, i)), codexUser(ts, "ship code"))
				cumIn += 8000
				cumOut += 1625
				lines = append(lines, codexTokenLine(ts, cumIn, 0, cumOut))
			}
			for i := 0; i < 4; i++ {
				ts := fmt.Sprintf("%s 11:%02d", day, i)
				lines = append(lines, codexLine("turn_context", ts, fmt.Sprintf(`{"model":"gpt-5.6-sol","turn_id":"s-%d-%d-%d"}`, mi, d, i)), codexUser(ts, "review diff"))
				cumIn += 9000
				cumOut += 1625
				lines = append(lines, codexTokenLine(ts, cumIn, 0, cumOut))
			}
			tsM := day + " 12:00"
			lines = append(lines, codexLine("turn_context", tsM, fmt.Sprintf(`{"model":"gpt-5.6-mini","turn_id":"m-%d-%d"}`, mi, d)), codexUser(tsM, "rename var"))
			cumIn += 12000
			cumOut += 3000
			lines = append(lines, codexTokenLine(tsM, cumIn, 0, cumOut))
			write(t, filepath.Join(home, ".codex/sessions/2026", mo, fmt.Sprintf("%02d", 5+d*5), fmt.Sprintf("rollout-cx-%d-%d.jsonl", mi, d)), lines...)

			// Guardian auto-review rollout on the same day.
			var glines []string
			glines = append(glines, codexLine("session_meta", day+" 09:05", fmt.Sprintf(`{"id":"cx-g-%d-%d","source":{"subagent":{"other":"guardian"}},"thread_source":"guardian_review"}`, mi, d)))
			var gIn, gOut int64
			for i := 0; i < 30; i++ {
				ts := fmt.Sprintf("%s 13:%02d", day, i)
				glines = append(glines, codexLine("turn_context", ts, fmt.Sprintf(`{"model":"codex-auto-review","turn_id":"g-%d-%d-%d"}`, mi, d, i)))
				gIn += 800
				gOut += 120
				glines = append(glines, codexTokenLine(ts, gIn, 0, gOut))
			}
			write(t, filepath.Join(home, ".codex/sessions/2026", mo, fmt.Sprintf("%02d", 5+d*5), fmt.Sprintf("rollout-g-%d-%d.jsonl", mi, d)), glines...)
		}

		// Cursor IDE (no tokenCount): 40 user turns/month across 4 days (160/year).
		// 24 claude-opus-5-5 (60%), 12 default (30%), 4 composer-1 (10%).
		for d := 0; d < 4; d++ {
			cid := fmt.Sprintf("cur-%d-%d", mi, d)
			day := fmt.Sprintf("2026-%s-%02d", mo, 6+d*5)
			cursorKV["composerData:"+cid] = fmt.Sprintf(`{"createdAt":%d}`, ms(day+" 09:00"))
			for i := 0; i < 10; i++ {
				model := "claude-opus-5-5"
				if i >= 6 && i < 9 {
					model = "default"
				} else if i == 9 {
					model = "composer-1"
				}
				ts := fmt.Sprintf("%s 10:%02d", day, i)
				cursorKV[fmt.Sprintf("bubbleId:%s:u%02d", cid, i)] = fmt.Sprintf(
					`{"type":1,"createdAt":%q,"text":"edit file","modelInfo":{"modelName":%q},"tokenCount":{"inputTokens":0,"outputTokens":0}}`,
					at(ts), model)
				cursorKV[fmt.Sprintf("bubbleId:%s:a%02d", cid, i)] = fmt.Sprintf(
					`{"type":2,"createdAt":%q,"text":"done","tokenCount":{"inputTokens":0,"outputTokens":0}}`,
					at(fmt.Sprintf("%s 10:%02d", day, i)))
			}
		}

		// Pi: 30 messages/month across 4 days (120/year), 100% gemini-4-neon.
		for d := 0; d < 3; d++ {
			day := fmt.Sprintf("2026-%s-%02d", mo, 7+d*5)
			var plines []string
			plines = append(plines, fmt.Sprintf(`{"type":"session","id":"ps-%d-%d","cwd":"/repo","timestamp":%q}`, mi, d, at(day+" 09:00")))
			for i := 0; i < 10; i++ {
				ts := fmt.Sprintf("%s 14:%02d", day, i)
				plines = append(plines,
					piUserLine(fmt.Sprintf("pu-%d-%d-%d", mi, d, i), ts, "run test"),
					piReplyLine(fmt.Sprintf("pa-%d-%d-%d", mi, d, i), ts, "gemini-4-neon", 8000, 2000),
				)
			}
			write(t, filepath.Join(home, ".pi/agent/sessions/--repo--", fmt.Sprintf("s-%d-%d.jsonl", mi, d)), plines...)
		}
	}

	// Claude Code: only in November (simulating thirty-day transcript cleanup),
	// 60 messages across 4 days; 80% claude-fable-5-2, 20% claude-sonnet-5-5 by tokens.
	for d := 0; d < 4; d++ {
		day := fmt.Sprintf("2026-11-%02d", 8+d*5)
		var clines []string
		for i := 0; i < 12; i++ {
			ts := fmt.Sprintf("%s 16:%02d", day, i)
			clines = append(clines,
				withSession(claudeUser(fmt.Sprintf("cu-%d-%d", d, i), ts, "write code"), fmt.Sprintf("cs-%d", d)),
				claudeUsageReply(fmt.Sprintf("ca-%d-%d", d, i), fmt.Sprintf("cm-%d-%d", d, i), ts, "claude-fable-5-2", 8000, 2000),
			)
		}
		for i := 0; i < 3; i++ {
			ts := fmt.Sprintf("%s 17:%02d", day, i)
			clines = append(clines,
				withSession(claudeUser(fmt.Sprintf("cus-%d-%d", d, i), ts, "check lint"), fmt.Sprintf("cs-%d", d)),
				claudeUsageReply(fmt.Sprintf("cas-%d-%d", d, i), fmt.Sprintf("cms-%d-%d", d, i), ts, "claude-sonnet-5-5", 8000, 2000),
			)
		}
		write(t, filepath.Join(home, ".claude/projects/repo", fmt.Sprintf("cs-%d.jsonl", d)), clines...)
	}

	cursorStore(t, home, cursorKV)

	r := Collect(home, Options{Year: 2026, Location: time.UTC})

	// Cursor IDE has zero tokenCount so tokens remain unavailable.
	if r.Agents["cursor"].Tokens != nil || !slices.Contains(r.Agents["cursor"].Unavailable, "tokens") {
		t.Fatalf("cursor tokens should remain unavailable: %+v", r.Agents["cursor"])
	}

	c5 := findCard(t, r, "models")
	c6 := findCard(t, r, "models_by_agent")

	// 1. Headline == Card 05 year rank #1 == loyal model == every month's top.
	mostUsed := c5.Vars["most_used"].(string)
	ranked := c5.Vars["ranked_models"].([]string)
	periods := c5.Vars["time_periods"].([]ModelPeriod)
	if mostUsed != "gpt-6-astra" || ranked[0] != "gpt-6-astra" {
		t.Fatalf("headline=%q ranked=%v, want gpt-6-astra first", mostUsed, ranked)
	}
	if c5.Vars["time_headline"] != "You stayed loyal: GPT 6 Astra" {
		t.Fatalf("time_headline = %q, want loyal GPT 6 Astra", c5.Vars["time_headline"])
	}
	for _, p := range periods {
		if p.Model != mostUsed {
			t.Fatalf("period %s top = %q, want %q", p.Key, p.Model, mostUsed)
		}
	}

	// 2. Reconcile Card 05 monthly shares directly from the same per-agent
	// monthly data that sums to Card 06's per-agent splits.
	rollup := modelRollup(r)
	summedFromMonths := map[string]float64{}
	for _, moScores := range rollup.monthScores {
		for model, v := range moScores {
			summedFromMonths[model] += v
		}
	}
	for model, want := range rollup.yearScores {
		if math.Abs(summedFromMonths[model]-want) > 1e-9 {
			t.Fatalf("year score mismatch for %s: sum(months)=%v year=%v", model, summedFromMonths[model], want)
		}
	}
	// Verify every period's reported percent matches the weighted per-agent formula.
	for _, p := range periods {
		expected := map[string]float64{}
		var total float64
		for _, s := range r.Agents {
			byMonth, year, _ := agentModelProfile(s)
			var yTot float64
			for _, v := range year {
				yTot += v
			}
			if yTot == 0 {
				continue
			}
			w := float64(max(s.MessagesFromMe, 1))
			for model, v := range byMonth[p.Key] {
				contrib := w * v / yTot
				expected[model] += contrib
				total += contrib
			}
		}
		for _, sh := range p.Parts {
			wantPct := round1(expected[sh.Model] / total * 100)
			if sh.Percent != wantPct {
				t.Fatalf("period %s model %s: got %.1f%%, want %.1f%%", p.Key, sh.Model, sh.Percent, wantPct)
			}
		}
	}

	// 3. Claude Fable 5.2 must reach a meaningful share (>=10%) in November
	// despite Claude's thirty-day window, and codex-auto-review must be absent.
	novFound := false
	for _, p := range periods {
		if p.Key != "2026-11" {
			continue
		}
		for _, sh := range p.Parts {
			if sh.Model == "claude-fable-5-2" {
				novFound = true
				if sh.Percent < 15 {
					t.Fatalf("claude-fable-5-2 November share too small: %.1f%%", sh.Percent)
				}
			}
		}
	}
	if !novFound {
		t.Fatalf("claude-fable-5-2 missing from November period: %+v", periods)
	}

	// 4. Card 06 lists all four agents with clean splits and no codex-auto-review.
	rows := c6.Vars["rows"].([]AgentModels)
	if len(rows) != 4 {
		t.Fatalf("expected 4 agent rows, got %d: %+v", len(rows), rows)
	}
	for _, row := range rows {
		for _, sh := range row.Split {
			if sh.Model == "codex-auto-review" {
				t.Fatalf("codex-auto-review leaked into card 06 agent %s", row.Agent)
			}
		}
		if row.Agent == "cursor" && row.Per != "turns" {
			t.Fatalf("cursor without tokens should split by turns, got %q", row.Per)
		}
		if row.Agent != "cursor" && row.Per != "tokens" {
			t.Fatalf("agent %s with tokens should split by tokens, got %q", row.Agent, row.Per)
		}
	}
	if !strings.Contains(c5.Footnote, ClaudeCleanupNote) {
		t.Fatalf("expected Claude cleanup note on card 05: %q", c5.Footnote)
	}
}

// TestIsolateAgentHomesIgnoresHostHistory stands in for running the Collect
// tests on a machine whose own agents were active on different dates and in
// different zones: that history reaches Collect through the env overrides,
// and isolateAgentHomes must keep all of it out.
func TestIsolateAgentHomesIgnoresHostHistory(t *testing.T) {
	auckland := time.FixedZone("Auckland", 13*3600)
	losAngeles := time.FixedZone("Los Angeles", -8*3600)
	instants := []time.Time{
		time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 1, 0, 30, 0, 0, auckland),
		time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 3, 14, 12, 0, 0, losAngeles),
		time.Date(2026, 12, 31, 23, 30, 0, 0, losAngeles),
		time.Date(2027, 1, 1, 0, 30, 0, 0, auckland),
		time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC),
	}
	cursorHome, claudeHome := t.TempDir(), t.TempDir()
	for i, when := range instants {
		writeCursorCLIStore(t, cursorHome, "/host", cursorCLIFixture{
			id:        fmt.Sprintf("host-chat-%d", i),
			createdAt: when.UnixMilli(),
			model:     "auto-smart",
			messages: []any{
				map[string]any{"role": "user", "content": "host work"},
				map[string]any{"role": "assistant", "content": "ok"},
			},
		})
		stamp := when.In(loc).Format("2006-01-02 15:04")
		write(t, filepath.Join(claudeHome, "projects/host", fmt.Sprintf("host-%d.jsonl", i)),
			withSession(claudeUser(fmt.Sprintf("hu-%d", i), stamp, "host work"), fmt.Sprintf("host-%d", i)),
			claudeUsageReply(fmt.Sprintf("ha-%d", i), fmt.Sprintf("hm-%d", i), stamp, "claude-host-1", 8000, 2000),
		)
	}
	t.Setenv("CURSOR_CONFIG_DIR", cursorHome)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)
	t.Setenv("GROK_HOME", "")
	leaked := Collect(t.TempDir(), Options{Year: 2026, Location: time.UTC})
	if leaked.Agents["cursor"].Sessions == 0 || leaked.Agents["claude"].Sessions == 0 {
		t.Fatalf("host history should reach Collect through the env overrides: %+v", leaked.Agents)
	}

	isolateAgentHomes(t)
	r := Collect(t.TempDir(), Options{Year: 2026, Location: time.UTC})
	if len(r.Agents) != 0 {
		t.Fatalf("host history leaked into an empty home: %+v", r.Agents)
	}
}

// TestCursorIDETokenCount verifies Cursor IDE state.vscdb bubbleId tokenCount
// handling: nonzero counts populate tokens, tokens_by_model, tokens_by_month,
// and switch model splits to tokens; zero/missing counts keep tokens unavailable.
func TestCursorIDETokenCount(t *testing.T) {
	isolateAgentHomes(t)
	t.Run("nonzero tokenCount populates tokens and model splits", func(t *testing.T) {
		home := t.TempDir()
		kv := map[string]string{
			// Day 1: modelInfo on user bubble, tokenCount on assistant bubble (inherited model).
			"composerData:c1": `{"createdAt":` + fmt.Sprint(ms("2026-09-10 10:00")) + `}`,
			"bubbleId:c1:b1":  `{"type":1,"createdAt":"` + at("2026-09-10 10:00") + `","text":"refactor handler","modelInfo":{"modelName":"claude-opus-5-5"}}`,
			"bubbleId:c1:b2":  `{"type":2,"createdAt":"` + at("2026-09-10 10:01") + `","text":"done","tokenCount":{"inputTokens":6000,"outputTokens":2000}}`,
			// Day 2: tokenCount and modelInfo on the same assistant bubble; zero-token bubble ignored.
			"composerData:c2": `{"createdAt":` + fmt.Sprint(ms("2026-09-11 10:00")) + `}`,
			"bubbleId:c2:b1":  `{"type":1,"createdAt":"` + at("2026-09-11 10:00") + `","text":"quick edit","modelInfo":{"modelName":"gpt-5.6-sol"},"tokenCount":{"inputTokens":0,"outputTokens":0}}`,
			"bubbleId:c2:b2":  `{"type":2,"createdAt":"` + at("2026-09-11 10:01") + `","text":"ok","modelInfo":{"modelName":"gpt-5.6-sol"},"tokenCount":{"inputTokens":1500,"outputTokens":500}}`,
			// Day 3: user turns on gpt-5.6-sol (more turns, fewer tokens overall).
			"composerData:c3": `{"createdAt":` + fmt.Sprint(ms("2026-09-12 10:00")) + `}`,
			"bubbleId:c3:b1":  `{"type":1,"createdAt":"` + at("2026-09-12 10:00") + `","text":"one","modelInfo":{"modelName":"gpt-5.6-sol"}}`,
			"bubbleId:c3:b2":  `{"type":1,"createdAt":"` + at("2026-09-12 10:05") + `","text":"two","modelInfo":{"modelName":"gpt-5.6-sol"}}`,
			// Out-of-year bubble must be ignored.
			"composerData:old": `{"createdAt":` + fmt.Sprint(ms("2025-12-30 10:00")) + `}`,
			"bubbleId:old:b1":  `{"type":1,"createdAt":"` + at("2025-12-30 10:00") + `","text":"old","modelInfo":{"modelName":"gpt-5.6-sol"},"tokenCount":{"inputTokens":99999,"outputTokens":1}}`,
		}
		cursorStore(t, home, kv)
		r := Collect(home, Options{Year: 2026, Location: time.UTC})
		u := r.Agents["cursor"]
		if u.Tokens == nil || *u.Tokens != (Tokens{Input: 7500, Output: 2500, Total: 10000}) {
			t.Fatalf("cursor tokens = %+v, want 7500/2500/10000", u.Tokens)
		}
		if got := u.TokensByModel["claude-opus-5-5"]; got != (Tokens{Input: 6000, Output: 2000, Total: 8000}) {
			t.Fatalf("claude-opus-5-5 tokens = %+v", got)
		}
		if got := u.TokensByModel["gpt-5.6-sol"]; got != (Tokens{Input: 1500, Output: 500, Total: 2000}) {
			t.Fatalf("gpt-5.6-sol tokens = %+v", got)
		}
		if u.TokensByMonth["2026-09"]["claude-opus-5-5"] != 8000 || u.TokensByMonth["2026-09"]["gpt-5.6-sol"] != 2000 {
			t.Fatalf("tokens_by_month = %+v", u.TokensByMonth)
		}
		if slices.Contains(u.Unavailable, "tokens") || slices.Contains(u.Unavailable, "token_spread") {
			t.Fatalf("tokens should be available: %v", u.Unavailable)
		}
		// Card 06 must split by tokens (80% claude-opus-5-5), not turns (75% gpt-5.6-sol).
		c6 := findCard(t, r, "models_by_agent")
		rows := c6.Vars["rows"].([]AgentModels)
		if len(rows) != 1 || rows[0].Per != "tokens" || rows[0].Split[0].Model != "claude-opus-5-5" || rows[0].Split[0].Percent != 80 {
			t.Fatalf("card 06 cursor split = %+v", rows)
		}
	})

	t.Run("zero or missing tokenCount keeps tokens unavailable", func(t *testing.T) {
		home := t.TempDir()
		kv := map[string]string{
			// Occupancy fields (contextTokensUsed, promptTokenBreakdown, etc.) must never
			// be treated as token usage; all-zero tokenCount must keep tokens unavailable.
			"composerData:c1": `{"createdAt":` + fmt.Sprint(ms("2026-09-10 10:00")) + `,"usageData":{},"contextTokensUsed":228000,"contextUsagePercent":89,"modelConfig":{"modelName":"fallback-model"}}`,
			"bubbleId:c1:b1":  `{"type":1,"createdAt":"` + at("2026-09-10 10:00") + `","text":"hello","modelInfo":{"modelName":"claude-opus-5-5"},"tokenCount":{"inputTokens":0,"outputTokens":0},"contextWindowStatusAtCreation":{"tokensUsed":200000}}`,
			"bubbleId:c1:b2":  `{"type":2,"createdAt":"` + at("2026-09-10 10:01") + `","text":"hi","tokenCount":{"inputTokens":0,"outputTokens":0},"promptTokenBreakdown":{"totalUsedTokens":220000}}`,
			// Composer with no bubble modelInfo falls back to composerData.modelConfig.modelName.
			"composerData:c2": `{"createdAt":` + fmt.Sprint(ms("2026-09-11 10:00")) + `,"usageData":{},"modelConfig":{"modelName":"composer-fallback"}}`,
			"bubbleId:c2:b1":  `{"type":1,"createdAt":"` + at("2026-09-11 10:00") + `","text":"again","tokenCount":{"inputTokens":0,"outputTokens":0}}`,
		}
		cursorStore(t, home, kv)
		r := Collect(home, Options{Year: 2026, Location: time.UTC})
		u := r.Agents["cursor"]
		if u.Tokens != nil || u.TokensByModel != nil || u.TokensByMonth != nil {
			t.Fatalf("expected nil tokens when zero/absent, got tokens=%+v byModel=%+v byMonth=%+v", u.Tokens, u.TokensByModel, u.TokensByMonth)
		}
		if !slices.Contains(u.Unavailable, "tokens") || !slices.Contains(u.Unavailable, "token_spread") {
			t.Fatalf("expected tokens unavailable, got %v", u.Unavailable)
		}
		if u.Models == nil || u.Models.ByModel["claude-opus-5-5"] != 1 || u.Models.ByModel["composer-fallback"] != 1 || u.Models.ByModel["fallback-model"] != 0 {
			t.Fatalf("expected primary bubble modelInfo and session fallback only when bubble modelInfo absent, got %+v", u.Models)
		}
	})
}

func TestShortModelLabel(t *testing.T) {
	cases := map[string]string{
		"claude-fable-5-2":         "Fable 5.2",
		"claude-opus-5-5":          "Opus 5.5",
		"claude-opus-4-5-20251101": "Opus 4.5",
		"claude-sonnet-5-5":        "Sonnet 5.5",
		"claude-3-5-sonnet-202410": "Sonnet 3.5",
		"claude-haiku-4-5":         "Haiku 4.5",
		"gemini-4-neon":            "Neon 4",
		"gemini-4-carbon":          "Carbon 4",
		"gemini-2.5-pro":           "Pro 2.5",
		"gpt-6-astra":              "Astra 6",
		"gpt-5.6-sol":              "Sol 5.6",
		"gpt-5.6-sol-fast":         "Sol 5.6",
		"gpt-5.6-mini":             "Mini 5.6",
		"gpt-5.3":                  "GPT 5.3",
		"gpt-4o":                   "GPT 4o",
		"grok-4.7":                 "Grok 4.7",
		"muse-wonder-1.0":          "Wonder 1.0",
		"composer-1":               "Composer 1",
		"composer-2.5-fast":        "Composer 2.5",
		"default":                  "Auto",
		"":                         "Auto",
	}
	for id, want := range cases {
		if got := ShortModelLabel(id); got != want {
			t.Errorf("ShortModelLabel(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestTokensByModelWithoutTokensByMonthDistributesAcrossMonths(t *testing.T) {
	// Reproduces 0.5.30-style exports where TokensByModel and Models.ByMonth exist
	// but TokensByMonth is absent. Each model's year tokens must distribute across
	// its monthly use shares so sum_month(monthScores[m][model]) == yearScores[model].
	r := Report{
		Year: 2026,
		Agents: map[string]Stats{
			"claude": {
				Sessions:       40,
				MessagesFromMe: 300,
				TokensByModel: map[string]Tokens{
					"claude-fable-5-2":  {Total: 100_000_000},
					"claude-sonnet-5-5": {Total: 20_000_000},
					"claude-haiku-4-5":  {Total: 12_000_000}, // missing from ByMonth: falls back to overall monthly share
				},
				Models: &ModelStats{
					CountedPer: "reply",
					Days:       14,
					ByModel: map[string]int{
						"claude-fable-5-2":  80,
						"claude-sonnet-5-5": 20,
					},
					ByMonth: map[string]map[string]int{
						"2026-10": {"claude-fable-5-2": 20, "claude-sonnet-5-5": 10}, // 30 total uses (30%)
						"2026-11": {"claude-fable-5-2": 60, "claude-sonnet-5-5": 10}, // 70 total uses (70%)
					},
				},
			},
			"codex": {
				Sessions:       60,
				MessagesFromMe: 300,
				TokensByMonth: map[string]map[string]int64{
					"2026-10": {"gpt-6-astra": 50_000_000},
					"2026-11": {"gpt-6-astra": 50_000_000},
				},
				TokensByModel: map[string]Tokens{
					"gpt-6-astra": {Total: 100_000_000},
				},
				Models: &ModelStats{
					CountedPer: "turn",
					Days:       20,
					ByModel:    map[string]int{"gpt-6-astra": 100},
					ByMonth:    map[string]map[string]int{"2026-10": {"gpt-6-astra": 50}, "2026-11": {"gpt-6-astra": 50}},
				},
			},
		},
	}

	rollup := modelRollup(r)
	summed := map[string]float64{}
	for _, mo := range rollup.monthScores {
		for model, v := range mo {
			summed[model] += v
		}
	}
	for model, want := range rollup.yearScores {
		if math.Abs(summed[model]-want) > 1e-9 {
			t.Fatalf("sum_month(%s) = %v, want yearScore %v", model, summed[model], want)
		}
	}
	// Claude Fable 5.2 must have 25% of its weight in Oct (20/80) and 75% in Nov (60/80).
	octFable := rollup.monthScores["2026-10"]["claude-fable-5-2"]
	novFable := rollup.monthScores["2026-11"]["claude-fable-5-2"]
	if novFable <= 0 || math.Abs(novFable/octFable-3.0) > 1e-9 {
		t.Fatalf("expected 3:1 Nov:Oct split for claude-fable-5-2, got oct=%v nov=%v", octFable, novFable)
	}
	// Haiku (not in Models.ByMonth) splits by overall monthly share (30% Oct, 70% Nov).
	octHaiku := rollup.monthScores["2026-10"]["claude-haiku-4-5"]
	novHaiku := rollup.monthScores["2026-11"]["claude-haiku-4-5"]
	if octHaiku <= 0 || math.Abs(novHaiku/octHaiku-(70.0/30.0)) > 1e-9 {
		t.Fatalf("expected 7:3 Nov:Oct fallback for claude-haiku-4-5, got oct=%v nov=%v", octHaiku, novHaiku)
	}
}

func TestModelRollupWeightFallbackAndMinDaysAlignment(t *testing.T) {
	// 1) MessagesFromMe == 0 must use real activity (Sessions / Models.Uses / tokens),
	//    never equal weight 1 across agents.
	rZeroMsg := Report{
		Year: 2026,
		Agents: map[string]Stats{
			"codex": {
				Sessions:       120,
				MessagesFromMe: 0,
				TokensByMonth: map[string]map[string]int64{
					"2026-09": {"gpt-6-astra": 60_000_000},
					"2026-10": {"gpt-6-astra": 60_000_000},
				},
				TokensByModel: map[string]Tokens{"gpt-6-astra": {Total: 120_000_000}},
				Models: &ModelStats{
					CountedPer: "turn", Days: 20, Uses: 500,
					ByModel: map[string]int{"gpt-6-astra": 500},
					ByMonth: map[string]map[string]int{"2026-09": {"gpt-6-astra": 250}, "2026-10": {"gpt-6-astra": 250}},
				},
			},
			"pi": {
				Sessions:       5,
				MessagesFromMe: 0,
				Models: &ModelStats{
					CountedPer: "reply", Days: 4, Uses: 12,
					ByModel: map[string]int{"gemini-4-neon": 12},
					ByMonth: map[string]map[string]int{"2026-09": {"gemini-4-neon": 6}, "2026-10": {"gemini-4-neon": 6}},
				},
			},
		},
	}
	rollup := modelRollup(rZeroMsg)
	if topScore(rollup.yearScores) != "gpt-6-astra" {
		t.Fatalf("expected gpt-6-astra (120 sessions) to outweigh gemini-4-neon (5 sessions), got %+v", rollup.yearScores)
	}
	if math.Abs(rollup.yearScores["gpt-6-astra"]-120) > 1e-9 || math.Abs(rollup.yearScores["gemini-4-neon"]-5) > 1e-9 {
		t.Fatalf("unexpected fallback weights: %+v", rollup.yearScores)
	}

	// 2) Short-lived agent (< modelAgentMinDays = 3) must be excluded from Card 05
	//    rollup when >= 1 agent qualifies, matching Card 06 exclusion.
	rShort := Report{
		Year: 2026,
		Agents: map[string]Stats{
			"codex": {
				Sessions:       40,
				MessagesFromMe: 100,
				Models: &ModelStats{
					CountedPer: "turn", Days: 15, Uses: 100,
					ByModel: map[string]int{"gpt-6-astra": 100},
					ByMonth: map[string]map[string]int{"2026-09": {"gpt-6-astra": 50}, "2026-10": {"gpt-6-astra": 50}},
				},
			},
			"grok": {
				Sessions:       7,
				MessagesFromMe: 500, // huge burst over only 2 days: Card 06 excludes it, Card 05 must too
				Models: &ModelStats{
					CountedPer: "session", Days: 2, Uses: 7,
					ByModel: map[string]int{"grok-4.7": 7},
					ByMonth: map[string]map[string]int{"2026-09": {"grok-4.7": 7}},
				},
			},
		},
	}
	c5, ok := modelsCard(rShort)
	if !ok {
		t.Fatal("expected models card")
	}
	if c5.Vars["most_used"] != "gpt-6-astra" {
		t.Fatalf("short-lived agent (<3 days) must not hijack Card 05 headline: got %v", c5.Vars["most_used"])
	}
	for _, m := range c5.Vars["models"].([]string) {
		if m == "grok-4.7" {
			t.Fatalf("short-lived agent's model leaked into Card 05 models: %v", c5.Vars["models"])
		}
	}
}
