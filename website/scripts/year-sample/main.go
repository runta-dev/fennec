//go:build ignore

// Command year-sample regenerates the demo cards on the website's Your Year
// with Agents page (website/public/year/*.webp). It writes synthetic Codex,
// Claude Code and Cursor logs for one made-up Conductor year (2B tokens) into
// a temporary home, runs them through the real wrapped.Collect and
// render.Write, and converts six of the PNG cards to webp with local Chrome.
// Every number is demo data, not a real person.
//
// -persona picks another of the eight personas. The year keeps the same 2B
// tokens and the same agents, and changes only what the persona rule reads:
// the hours (night), whether sessions overlap across agents (squad) and how
// long the prompts are (chatty). For those it writes only the cards that
// differ by persona (tokens, persona, rhythm, crew, by-agent) into
// <site>/<persona>/; the page shares the Conductor's words and notes cards.
//
// From the repo root:
//
//	go run website/scripts/year-sample/main.go
//
// Run it from a checkout whose internal/wrapped is the shipping renderer
// (the current cards come from main 60fea2a7), then copy the webps here.
//
// Flags: -out (PNG dir, outside the repo; default a temp dir), -chrome (path),
// -site (where the webps go; default website/public/year). On Linux the
// cards fall back to Inter (trailer/web/fonts), loaded through a temporary
// fontconfig so nothing is installed.
package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"

	_ "modernc.org/sqlite"
)

// Token totals per agent; they add up to exactly 2B.
var tokenTarget = map[string]int64{
	"codex":  1_000_000_000,
	"claude": 600_000_000,
	"cursor": 400_000_000,
}

// webp files on the site, by card ID.
// personaCards are the cards that differ by persona; other personas get only
// these. Tokens is here because its lead line drops "crew" for a solo persona
// (the total is the same 2B in every year).
var personaCards = map[string]bool{"tokens": true, "persona": true, "rhythm": true, "crew": true, "models_by_agent": true}

var siteCards = map[string]string{
	"tokens":          "tokens.webp",
	"words":           "words.webp",
	"crew":            "crew.webp",
	"rhythm":          "rhythm.webp",
	"models_by_agent": "models-by-agent.webp",
	"persona":         "persona.webp",
	"notes":           "notes.webp",
}

var loc = time.FixedZone("demo", -8*3600)

var vocab = strings.Fields(`fix the failing test in login flow add retry to upload handler
refactor settings page split component rename helper update docs check build logs
review diff for api client tighten types on parser bump dependency clean up migration
make the sidebar sticky wire search to backend cache results add loading state
write unit tests for billing cover edge case when token expires keep it small`)

type msg struct {
	when  time.Time
	text  string
	model string
}

type sess struct {
	agent string
	id    string
	msgs  []msg
}

func main() {
	out := flag.String("out", "", "PNG output dir (outside the repo or gitignored); default a temp dir")
	chrome := flag.String("chrome", "", "Chrome path; default render.FindChrome")
	site := flag.String("site", "website/public/year", "where the webp cards go")
	want := flag.String("persona", "conductor", "persona ID from internal/wrapped/persona.go")
	flag.Parse()
	who := wrapped.PersonaByID(*want)
	if who.ID == "" {
		fail("unknown persona %q", *want)
	}

	// Keep the fixture hermetic: no agent home overrides from this machine.
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GROK_HOME", "CURSOR_CONFIG_DIR"} {
		os.Setenv(k, "")
	}
	home, err := os.MkdirTemp("", "year-sample-home-")
	check(err)
	defer os.RemoveAll(home)

	sessions := plan(who)
	assistant := map[string]int{}
	for _, s := range sessions {
		assistant[s.agent] += len(s.msgs)
	}
	share := map[string]*splitter{}
	for a, total := range tokenTarget {
		share[a] = &splitter{left: total, n: assistant[a]}
	}
	db := cursorDB(home)
	for _, s := range sessions {
		switch s.agent {
		case "codex":
			writeCodex(home, s, share["codex"])
		case "claude":
			writeClaude(home, s, share["claude"])
		case "cursor":
			writeCursor(db, s, share["cursor"])
		case "kimi":
			writeKimi(home, s)
		}
	}
	check(db.Close())

	r := wrapped.Collect(home, wrapped.Options{Year: 2026, Location: loc})
	fmt.Printf("persona: %s\n", r.Persona.Persona)
	fmt.Printf("total tokens: %d\n", r.Total.Tokens.Total)
	for _, a := range []string{"codex", "claude", "cursor", "kimi"} {
		st := r.Agents[a]
		var tok int64
		if st.Tokens != nil {
			tok = st.Tokens.Total
		}
		fmt.Printf("  %-6s tokens=%d prompts=%d words=%d sessions=%d\n", a, tok, st.MessagesFromMe, st.WordsFromMe, st.Sessions)
	}
	fmt.Printf("prompts=%d words=%d sessions=%d days=%d run=%dh busiest=%s %d:00 month=%s\n",
		r.Total.MessagesFromMe, r.Total.WordsFromMe, r.Total.Sessions, r.Total.ActiveDays,
		r.Total.TotalRunMinutes/60, r.Total.BusiestWeekday, r.Total.BusiestHour, r.Total.BusiestMonth)
	hasTokens := false
	for _, h := range r.Highlights {
		fmt.Printf("highlight: %s %q\n", h.ID, h.Display)
		hasTokens = hasTokens || h.ID == "total_tokens"
	}
	if r.Persona.Persona != who.ID {
		fail("persona is %q, want %s", r.Persona.Persona, who.ID)
	}
	if r.Total.Tokens.Total != 2_000_000_000 {
		fail("total tokens %d, want 2000000000", r.Total.Tokens.Total)
	}
	if !hasTokens {
		fail("persona highlights have no total_tokens")
	}
	r.ApplyAskResults([]wrapped.AgentQuote{
		{Agent: "codex", Line: "Thanks for the clear asks all year. Shipping with you never gets old."},
		{Agent: "claude", Line: "You always bring the thoughtful questions and keep the whole build calm."},
		{Agent: "cursor", Line: "Fast handoffs, tight edits, and clean diffs. Always ready for the next ship."},
	}, nil)

	dir := *out
	if dir == "" {
		dir, err = os.MkdirTemp("", "year-sample-out-")
		check(err)
	}
	useInter(home)
	path := render.FindChrome(home, *chrome)
	if path == "" {
		fail("no local Chrome; pass -chrome")
	}
	check(render.Write(r, dir, path, "Alex", os.Stdout))
	dstDir := *site
	if who.ID != "conductor" {
		dstDir = filepath.Join(*site, who.ID)
		check(os.MkdirAll(dstDir, 0o755))
	}
	for n, c := range r.Cards {
		fmt.Printf("card %d: %s\n", n+1, c.ID)
		name, ok := siteCards[c.ID]
		if !ok || who.ID != "conductor" && !personaCards[c.ID] {
			continue
		}
		png := filepath.Join(dir, fmt.Sprintf("card-%d.png", n+1))
		dst := filepath.Join(dstDir, name)
		toWebP(path, png, dst)
		fmt.Printf("%s -> %s\n", png, dst)
	}
}

// plan lays out one year for persona p. The Conductor year is short daytime
// prompts (mostly 9 AM to 5 PM, busiest Tuesday at 10 AM, March the busiest
// month), spread across Codex, Claude and Cursor sessions that run side by
// side. A night persona moves the same days to the evening and small hours
// (busiest at 10 PM), a chatty one writes long prompts, and a solo one goes
// through planSolo instead.
func plan(p wrapped.Persona) []sess {
	rng := rand.New(rand.NewPCG(2026, 141))
	if !p.Squad {
		return planSolo(rng, p)
	}
	var out []sess
	n := 0
	hours := []int{8, 9, 9, 10, 10, 10, 10, 11, 11, 13, 14, 14, 15, 16, 17, 20}
	peak := 10
	if p.Night {
		hours = []int{20, 21, 21, 22, 22, 22, 22, 23, 23, 24, 25, 25, 26, 27, 14, 16}
		peak = 22
	}
	for d := time.Date(2026, 1, 5, 0, 0, 0, 0, loc); d.Before(time.Date(2026, 11, 26, 0, 0, 0, 0, loc)); d = d.AddDate(0, 0, 1) {
		wd := d.Weekday()
		if wd == time.Sunday || wd == time.Saturday && rng.IntN(6) != 0 || wd != time.Saturday && rng.IntN(100) < 14 {
			continue
		}
		perAgent := map[string]int{"cursor": 3, "codex": 2, "claude": 2, "kimi": 1}
		if wd == time.Tuesday {
			perAgent["codex"]++
		}
		if d.Month() == time.March {
			perAgent["cursor"]++
			perAgent["codex"]++
			perAgent["claude"]++
			perAgent["kimi"]++
		}
		for _, agent := range []string{"cursor", "codex", "claude", "kimi"} {
			for i := 0; i < perAgent[agent]; i++ {
				n++
				start := hours[rng.IntN(len(hours))]
				if i == 0 && (wd == time.Tuesday || rng.IntN(3) == 0) {
					start = peak
				}
				t := d.Add(time.Duration(start)*time.Hour + time.Duration(rng.IntN(40))*time.Minute)
				turns := 2 + rng.IntN(4)
				switch agent {
				case "cursor":
					turns = 1 + rng.IntN(3)
				case "codex":
					turns = 5 + rng.IntN(4)
				case "claude":
					if rng.IntN(40) == 0 {
						turns = 18 + rng.IntN(8)
					}
				}
				s := sess{agent: agent, id: fmt.Sprintf("%s-%04d", agent, n)}
				for k := 0; k < turns; k++ {
					s.msgs = append(s.msgs, msg{when: t, text: prompt(rng, agent, k == 0, p.Chatty), model: model(agent, rng)})
					t = t.Add(time.Duration(4+rng.IntN(8)) * time.Minute)
				}
				out = append(out, s)
			}
		}
	}
	return out
}

// planSolo is a year with one agent at a time: sessions on a day run back to
// back, never side by side, and Codex takes most of the prompts, so no squad
// rule holds. Claude, Cursor and Kimi still get a little work, which keeps the
// agents and token totals the same as the squad years.
func planSolo(rng *rand.Rand, p wrapped.Persona) []sess {
	var out []sess
	n := 0
	for d := time.Date(2026, 1, 5, 0, 0, 0, 0, loc); d.Before(time.Date(2026, 11, 26, 0, 0, 0, 0, loc)); d = d.AddDate(0, 0, 1) {
		wd := d.Weekday()
		if wd == time.Sunday || wd == time.Saturday && rng.IntN(6) != 0 || wd != time.Saturday && rng.IntN(100) < 14 {
			continue
		}
		day := []string{"codex", "codex", "claude", "codex", "cursor", "codex"}
		if wd == time.Tuesday || d.Month() == time.March {
			day = append(day, "codex")
		}
		if rng.IntN(3) == 0 {
			day = append(day, "kimi")
		}
		start := 9 + rng.IntN(2)
		if p.Night {
			start = 20 + rng.IntN(3)
		}
		t := d.Add(time.Duration(start)*time.Hour + time.Duration(rng.IntN(40))*time.Minute)
		for _, agent := range day {
			n++
			turns := 2 + rng.IntN(3)
			switch agent {
			case "cursor":
				turns = 1 + rng.IntN(2)
			case "codex":
				turns = 5 + rng.IntN(4)
			case "kimi":
				turns = 1
			}
			s := sess{agent: agent, id: fmt.Sprintf("%s-%04d", agent, n)}
			for k := 0; k < turns; k++ {
				s.msgs = append(s.msgs, msg{when: t, text: prompt(rng, agent, k == 0, p.Chatty), model: model(agent, rng)})
				t = t.Add(time.Duration(4+rng.IntN(5)) * time.Minute)
			}
			t = t.Add(12 * time.Minute)
			out = append(out, s)
		}
	}
	return out
}

// prompt is mostly short; a session opens short (a Conductor hands off, it
// does not re-explain), while Kimi gets longer research briefs. A chatty
// persona writes every prompt long.
func prompt(rng *rand.Rand, agent string, opening, chatty bool) string {
	n := 5 + rng.IntN(11)
	if chatty && agent != "kimi" {
		n = 30 + rng.IntN(50)
	} else if agent == "kimi" {
		n = 90 + rng.IntN(60)
	} else if !opening && rng.IntN(10) < 2 {
		n = 30 + rng.IntN(50)
	}
	w := make([]string, n)
	for i := range w {
		w[i] = vocab[rng.IntN(len(vocab))]
	}
	return strings.Join(w, " ")
}

func model(agent string, rng *rand.Rand) string {
	switch agent {
	case "codex":
		return "gpt-5.6-sol"
	case "claude":
		if rng.IntN(10) < 7 {
			return "claude-opus-4-5-20251101"
		}
		return "claude-sonnet-4-5-20250929"
	}
	return "gpt-5"
}

// splitter hands out an agent's token total over its replies, exactly.
type splitter struct {
	left int64
	n    int
}

func (s *splitter) next() int64 {
	v := s.left / int64(s.n)
	s.n--
	s.left -= v
	return v
}

func iso(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func line(v any) string {
	b, err := json.Marshal(v)
	check(err)
	return string(b)
}

func writeFile(file string, lines []string) {
	check(os.MkdirAll(filepath.Dir(file), 0o700))
	check(os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
}

func project(id string) string { return "/Users/alex/code/demo-" + string("abc"[len(id)%3]) }

func writeCodex(home string, s sess, tok *splitter) {
	d := s.msgs[0].when
	file := filepath.Join(home, ".codex/sessions", d.Format("2006/01/02"), "rollout-"+s.id+".jsonl")
	ev := func(kind string, t time.Time, payload any) string {
		return line(map[string]any{"type": kind, "timestamp": iso(t), "payload": payload})
	}
	lines := []string{ev("session_meta", d, map[string]any{"id": s.id, "cwd": project(s.id)})}
	var in, cached, outT, total int64
	for i, m := range s.msgs {
		reply := m.when.Add(2 * time.Minute)
		lines = append(lines,
			ev("turn_context", m.when, map[string]any{"model": m.model, "turn_id": fmt.Sprintf("%s-t%d", s.id, i)}),
			ev("response_item", m.when, map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": m.text}}}),
			ev("response_item", reply, map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "Done."}}}),
		)
		x := tok.next()
		o := x / 20
		in += x - o
		cached += (x - o) * 9 / 10
		outT += o
		total += x
		lines = append(lines, ev("event_msg", reply, map[string]any{"type": "token_count", "info": map[string]any{"total_token_usage": map[string]int64{
			"input_tokens": in, "cached_input_tokens": cached, "output_tokens": outT, "total_tokens": total}}}))
	}
	writeFile(file, lines)
}

func writeClaude(home string, s sess, tok *splitter) {
	file := filepath.Join(home, ".claude/projects/demo", s.id+".jsonl")
	var lines []string
	for i, m := range s.msgs {
		reply := m.when.Add(2 * time.Minute)
		x := tok.next()
		o, cw := x/30, x/14
		in := x / 20
		cr := x - o - cw - in
		lines = append(lines,
			line(map[string]any{"type": "user", "uuid": fmt.Sprintf("%s-u%d", s.id, i), "cwd": project(s.id), "timestamp": iso(m.when),
				"message": map[string]any{"role": "user", "content": m.text}}),
			line(map[string]any{"type": "assistant", "uuid": fmt.Sprintf("%s-a%d", s.id, i), "requestId": fmt.Sprintf("%s-r%d", s.id, i), "timestamp": iso(reply),
				"message": map[string]any{"id": fmt.Sprintf("%s-m%d", s.id, i), "model": m.model, "content": []any{map[string]any{"type": "text", "text": "Done."}},
					"usage": map[string]int64{"input_tokens": in, "output_tokens": o, "cache_read_input_tokens": cr, "cache_creation_input_tokens": cw}}}),
		)
	}
	writeFile(file, lines)
}

func cursorDB(home string) *sql.DB {
	file := filepath.Join(home, "Library/Application Support/Cursor/User/globalStorage/state.vscdb")
	check(os.MkdirAll(filepath.Dir(file), 0o700))
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: file}).String())
	check(err)
	_, err = db.Exec("CREATE TABLE cursorDiskKV (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB)")
	check(err)
	return db
}

func writeCursor(db *sql.DB, s sess, tok *splitter) {
	put := func(k string, v any) {
		_, err := db.Exec("INSERT INTO cursorDiskKV VALUES (?, ?)", k, []byte(line(v)))
		check(err)
	}
	put("composerData:"+s.id, map[string]any{"composerId": s.id, "createdAt": s.msgs[0].when.UnixMilli(), "status": "completed",
		"workspaceIdentifier": map[string]any{"id": project(s.id)}, "modelConfig": map[string]any{"modelName": s.msgs[0].model}})
	for i, m := range s.msgs {
		x := tok.next()
		o, cw := x/25, x/12
		in := x / 15
		put(fmt.Sprintf("bubbleId:%s:u%d", s.id, i), map[string]any{"type": 1, "createdAt": iso(m.when), "text": m.text, "modelInfo": map[string]any{"modelName": m.model}})
		put(fmt.Sprintf("bubbleId:%s:a%d", s.id, i), map[string]any{"type": 2, "createdAt": iso(m.when.Add(2 * time.Minute)), "text": "Done.",
			"tokenCount": map[string]int64{"inputTokens": in, "outputTokens": o, "cacheReadTokens": x - o - cw - in, "cacheWriteTokens": cw}})
	}
}

func writeKimi(home string, s sess) {
	file := filepath.Join(home, ".kimi-code/sessions/demo", "session_"+s.id, "agents/main/wire.jsonl")
	var lines []string
	for _, m := range s.msgs {
		lines = append(lines,
			line(map[string]any{"type": "context.append_message", "agentId": "main", "time": m.when.UnixMilli(),
				"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": m.text}}, "origin": map[string]any{"kind": "user"}}}),
			line(map[string]any{"type": "context.append_loop_event", "agentId": "main", "time": m.when.Add(2 * time.Minute).UnixMilli(),
				"event": map[string]any{"type": "content.part", "part": map[string]any{"type": "text", "text": "Done."}}}),
		)
	}
	writeFile(file, lines)
}

var dataURL = regexp.MustCompile(`data:image/webp;base64,[A-Za-z0-9+/=]+`)

// useInter points Chrome's fontconfig at the repo's Inter, the card style's
// fallback after SF Pro, so Linux renders match the Mac ones closely.
func useInter(tmp string) {
	if _, err := os.Stat("trailer/web/fonts/Inter.ttf"); err != nil {
		return
	}
	fonts, err := filepath.Abs("trailer/web/fonts")
	check(err)
	conf := filepath.Join(tmp, "fonts.conf")
	check(os.WriteFile(conf, []byte(`<?xml version="1.0"?><!DOCTYPE fontconfig SYSTEM "fonts.dtd"><fontconfig>`+
		`<include ignore_missing="yes">/etc/fonts/fonts.conf</include><dir>`+fonts+`</dir>`+
		`<cachedir>`+filepath.Join(tmp, "fc-cache")+`</cachedir></fontconfig>`), 0o600))
	os.Setenv("FONTCONFIG_FILE", conf)
}

// toWebP scales a PNG card to 720x1280 and encodes it as webp with Chrome's
// own encoder (canvas.toDataURL), so the script needs nothing beyond the
// Chrome that renders the cards.
func toWebP(chrome, png, dst string) {
	raw, err := os.ReadFile(png)
	check(err)
	page := `<!doctype html><body><pre id=o></pre><script>
const i=new Image();i.onload=()=>{const c=document.createElement('canvas');c.width=720;c.height=1280;
const g=c.getContext('2d');g.imageSmoothingQuality='high';g.drawImage(i,0,0,720,1280);document.getElementById('o').textContent=c.toDataURL('image/webp',0.82)};
i.src='data:image/png;base64,` + base64.StdEncoding.EncodeToString(raw) + `';</script>`
	tmp, err := os.CreateTemp("", "year-webp-*.html")
	check(err)
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(page)
	check(err)
	check(tmp.Close())
	profile, err := os.MkdirTemp("", "year-webp-profile-")
	check(err)
	defer os.RemoveAll(profile)
	dom, err := exec.Command(chrome, "--headless=new", "--no-sandbox", "--disable-gpu", "--user-data-dir="+profile,
		"--virtual-time-budget=5000", "--dump-dom", "file://"+tmp.Name()).Output()
	check(err)
	m := dataURL.Find(dom)
	if m == nil {
		fail("chrome returned no webp for %s", png)
	}
	webp, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(string(m), "data:image/webp;base64,"))
	check(err)
	check(os.WriteFile(dst, webp, 0o644))
}

func check(err error) {
	if err != nil {
		fail("%v", err)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "year-sample: "+format+"\n", args...)
	os.Exit(1)
}
