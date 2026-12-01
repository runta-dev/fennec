// Package render draws a wrapped.Report as the v8 card deck: one
// self-contained HTML file (styles and art inlined as data: URLs, no
// network references) and, when a local Chrome is present, a PNG per card.
// Copy comes from the report's cards; nothing here adds numbers.
package render

import (
	"bytes"
	"embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"math"
	"strings"

	"fennec/internal/wrapped"
)

//go:embed assets/*
var assets embed.FS

var page = template.Must(template.New("deck.html.tmpl").Funcs(template.FuncMap{
	"slot": func(v view, id string) slotOf { return slotOf{v, id} },
}).ParseFS(assets, "assets/deck.html.tmpl"))

func dataURL(name, mime string) template.URL {
	data, err := assets.ReadFile("assets/" + name)
	if err != nil {
		return ""
	}
	return template.URL("data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data))
}

var icons = map[string]string{"claude": "claude-color.svg", "codex": "codex-color.svg", "cursor": "cursor.svg", "grok": "xai.svg", "fennec": "fennec.svg"}

var names = map[string]string{"claude": "Claude", "codex": "Codex", "cursor": "Cursor", "grok": "Grok Bot", "pi": "Pi", "kimi": "Kimi", "agy": "Antigravity", "fennec": "Fennec"}

// emoji per crew role, as HTML entities to keep the source ASCII.
var emoji = map[string]template.HTML{"claude": "&#x1F9E0;", "codex": "&#x1F3A5;", "cursor": "&#x1F6E0;&#xFE0F;", "grok": "&#x1F4CB;",
	"pi": "&#x1F9ED;", "kimi": "&#x1F50E;", "agy": "&#x1F4D0;", "guest": "&#x2B50;"}

type who struct {
	Name, Initial string
	Icon          template.URL
}

func agent(id string) who {
	name := names[id]
	if name == "" {
		name = id
	}
	w := who{Name: name, Initial: strings.ToUpper(name[:1])}
	if icons[id] != "" {
		w.Icon = dataURL(icons[id], "image/svg+xml")
	}
	return w
}

type brand struct {
	Fennec template.URL
	Tag    string
}

type row struct {
	Who                         who
	Emoji                       template.HTML
	Role, Stat, Tagline, Pasted string
	ID                          string
	Hidden                      bool
}

// PastePrompt is the fixed question the story page offers to copy for an
// agent without local logs; its answer is checked like --agent-line.
func PastePrompt() string {
	ids := make([]string, len(wrapped.Personas))
	for i, p := range wrapped.Personas {
		ids[i] = p.ID + " (" + p.Title + ")"
	}
	return "Write ONE line about how I work with you: at most 120 characters, no digits, kind and true. " +
		"Start with the one persona id that fits me best, then a | and the line. Persona ids: " + strings.Join(ids, ", ") +
		". Reply with that one line only, like: conductor | You keep the whole crew moving."
}

type pasteAgent struct{ ID, Name string }

type tokenRow struct {
	Who       who
	Total     string
	Untracked bool
}

// slotOf pairs the view with one card ID for the "slot" template, which
// draws that card; the deck ranges over the report's card order.
type slotOf struct {
	V  view
	ID string
}

// statBar is one persona axis drawn as an RPG stat bar; Class picks its
// colors in style.css.
type statBar struct {
	Trait, Level, Class, Axis, Left, Right string
	Icon                                   template.HTML
	Fill, Marker                           int
}

// badge is one achievement tile.
type badge struct {
	ID, Name, Perk, Tier string
	Icon                 template.HTML
}

type modelSeg struct {
	Label, Color string
	Pct          float64
}

type modelAgent struct {
	Who       who
	Per       string
	Segs      []modelSeg
	Untracked string
}

type tip struct {
	Label, Text, Because string
	Icon                 template.HTML
}

// statLook is each trait's bar class and icon.
var statLook = map[string]struct {
	class string
	icon  template.HTML
}{
	"Day": {"day", "&#x2600;&#xFE0F;"}, "Night": {"night", "&#x1F319;"},
	"Team": {"team", "&#x1F6E1;&#xFE0F;"}, "Solo": {"solo", "&#x1F5E1;&#xFE0F;"},
	"Chatty": {"chatty", "&#x1F4DC;"}, "Brief": {"brief", "&#x26A1;"},
}

// badgeIcons are the achievement emblems.
var badgeIcons = map[string]template.HTML{
	"attendance": "&#x1F4C5;", "year_rounder": "&#x1F5D3;&#xFE0F;", "sprint_artist": "&#x1F525;", "focus": "&#x23F3;", "concurrency": "&#x1F9ED;",
	"early_bird": "&#x1F305;", "prime_timer": "&#x1F31E;", "golden_hour": "&#x1F307;", "night_owl": "&#x1F989;", "witching_hour": "&#x1F52E;",
	"novelist": "&#x1F4D6;", "word_economist": "&#x2702;&#xFE0F;", "words": "&#x1F58B;&#xFE0F;", "heavy_lifter": "&#x1F3CB;&#xFE0F;",
	"agents": "&#x1FA84;", "models": "&#x1F48E;", "loyal_maestro": "&#x1F3BB;", "fresh_recruit": "&#x1F331;",
}

// refIcons mark each token comparison.
var refIcons = map[string]template.HTML{"left_pad": "&#x1F9E9;", "bee_movie": "&#x1F41D;", "context_window": "&#x1F9E0;",
	"star_wars": "&#x2728;", "floppy": "&#x1F4BE;", "harry_potter": "&#x26A1;", "apollo": "&#x1F680;"}

// modelColors color an agent's split in order; Others is gray.
var modelColors = []string{"#f07818", "#7b4dff", "#18b37e", "#1fb6ff"}

var tipLook = map[string]struct {
	label string
	icon  template.HTML
}{
	"tokens": {"Tokens", "&#x1FA99;"}, "words": {"Words", "&#x270D;&#xFE0F;"},
	"crew": {"Crew", "&#x1F3AC;"}, "rhythm": {"Rhythm", "&#x23F1;&#xFE0F;"},
}

// PersonaArtSlot is where persona id's art lives in assets; the files are
// placeholders until the redrawn persona images replace them one for one.
func PersonaArtSlot(id string) string { return "persona/" + id + ".svg" }

// PersonaArtFile is where the drawn art for slot id goes when it is present
// locally. Generated images are never committed, so the file is kept out of
// git and embedded only when it exists at build time.
func PersonaArtFile(id string) string { return "persona/art/" + id + ".png" }

// art is the drawn art for slot id when it was embedded, else fallback.
func art(id string, fallback template.URL) template.URL {
	if u := dataURL(PersonaArtFile(id), "image/png"); u != "" {
		return u
	}
	return fallback
}

type view struct {
	CSS        template.CSS
	Brand1     brand
	Brand      brand
	Tag        string
	Opening    template.URL
	Questions  []string
	Subs       []string
	Note       string
	Beats      map[string]*wrapped.Beat
	PersonaIDs string
	Words      struct {
		Speaker                           who
		Quote, Count, CountRest, Footnote string
		Eq                                wrapped.Equation
	}
	Crew struct {
		Speaker         who
		Quote, Footnote string
		Rows            []row
	}
	Rhythm struct {
		Speaker                        who
		Quote, Day, Hour, Month, Hours string
		Ticks                          []bool
	}
	Persona struct {
		Art                                    template.URL
		Slot, Verdict, Frame, Lead, Name, Line string
		Axes                                   []string
		Bars                                   []statBar
		Badges                                 []badge
		Crew                                   int
	}
	Tokens struct {
		Lead, Head, Unit, Exact, Footnote, Bound, Tagline, Stack string
		RefIcon                                                  template.HTML
		AtLeast                                                  bool
		Eq                                                       wrapped.Equation
		Rows                                                     []tokenRow
	}
	Models struct {
		Lead, Name, Tried, Footnote string
		Agents                      []modelAgent
	}
	Advice struct {
		Head, Footnote, Empty string
		Tips                  []tip
	}
	Order     []string
	Pos       map[string]int
	Only      string
	Story     bool
	HasPNG    bool
	HasMusic  bool
	ShareText string
	SharePNG  string
	Segments  []int
	JS        template.JS
	Prompt    string
	Pasteable []pasteAgent
	Name      string
}

// Options shape the story page: whether card PNGs and music.mp3 sit beside
// index.html.
type Options struct {
	PNG, Music bool
	// Name prefills the story page's "Sharing as" field; it stays in the
	// local page and never reaches the JSON report.
	Name string
	// SharePNG is the persona card's PNG, embedded so Share to X can hand
	// the image to the share sheet or the clipboard from a file:// page.
	SharePNG []byte
}

// quote takes the quoted part of `X says... "..."`.
func quote(line string) string {
	if i, j := strings.Index(line, `"`), strings.LastIndex(line, `"`); i >= 0 && j > i {
		return line[i+1 : j]
	}
	return line
}

func line(c wrapped.Card, i int) string {
	if i < len(c.Lines) {
		return c.Lines[i]
	}
	return ""
}

func num(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(math.Round(n))
	}
	return 0
}

// equation reads a card's book equation, typed or from JSON.
func equation(v any) wrapped.Equation {
	switch e := v.(type) {
	case wrapped.Equation:
		return e
	case map[string]any:
		return wrapped.Equation{Left: str(e["left"]), Sign: str(e["sign"]), Right: str(e["right"])}
	}
	return wrapped.Equation{}
}

func str(v any) string { s, _ := v.(string); return s }

func short(s string) string {
	if len(s) > 3 {
		return s[:3]
	}
	return s
}

func build(r wrapped.Report) view {
	css, _ := assets.ReadFile("assets/style.css")
	v := view{CSS: template.CSS(css), Tag: fmt.Sprintf("Agents Wrapped %d", r.Year)}
	fennec := dataURL("fennec.svg", "image/svg+xml")
	v.Brand1 = brand{fennec, "Agents Wrapped"} // card 1 is the same for everyone: no year
	v.Brand = brand{fennec, v.Tag}
	v.Opening = art("silhouette", dataURL(PersonaArtSlot("silhouette"), "image/svg+xml"))
	v.Pos = map[string]int{}
	v.Beats = map[string]*wrapped.Beat{}
	ids := make([]string, len(wrapped.Personas))
	for i, p := range wrapped.Personas {
		ids[i] = p.ID
	}
	v.PersonaIDs = strings.Join(ids, ",")
	for i, c := range r.Cards {
		v.Order = append(v.Order, c.ID)
		v.Pos[c.ID] = i + 1
		if c.Beat != nil {
			v.Beats[c.ID] = c.Beat
		}
		switch c.ID {
		case "tokens":
			v.Tokens.Lead, v.Tokens.Exact, v.Tokens.Footnote = line(c, 0), line(c, 2), c.Footnote
			head := strings.TrimSuffix(line(c, 1), " tokens.") // "2.4 billion" or "at least 2.4 billion"
			head, v.Tokens.AtLeast = strings.CutPrefix(head, "at least ")
			v.Tokens.Eq = equation(c.Vars["compare_eq"])
			v.Tokens.RefIcon = refIcons[str(c.Vars["compare_ref"])]
			v.Tokens.Tagline, v.Tokens.Stack = line(c, 4), str(c.Vars["stack_line"])
			v.Tokens.Head, v.Tokens.Unit, v.Tokens.Bound = head, "tokens.", str(c.Vars["bound_note"])
			if rows, ok := c.Vars["rows"].([]map[string]any); ok {
				for _, m := range rows {
					v.Tokens.Rows = append(v.Tokens.Rows, tokenRow{agent(str(m["agent"])), strings.TrimSuffix(str(m["line"]), " tokens"), m["untracked"] == true})
				}
			}
		case "opening":
			v.Note = c.Footnote
			if t := num(c.Vars["title_lines"]); t > 0 && t < len(c.Lines) {
				v.Questions, v.Subs = c.Lines[:t], c.Lines[t:]
			} else if n := len(c.Lines); n >= 2 {
				v.Questions, v.Subs = c.Lines[:n-1], c.Lines[n-1:]
			}
		case "words":
			v.Words.Speaker, v.Words.Quote, v.Words.Footnote = agent(c.Speaker), quote(line(c, 0)), c.Footnote
			v.Words.Count, v.Words.CountRest, _ = strings.Cut(line(c, 1), " ") // "106,232" / "words to me."
			v.Words.Eq = equation(c.Vars["book_eq"])
		case "crew":
			v.Crew.Speaker, v.Crew.Quote, v.Crew.Footnote = agent(c.Speaker), quote(line(c, 0)), c.Footnote
			rows, _ := c.Vars["rows"].([]map[string]any)
			for _, m := range rows {
				id := str(m["agent"])
				e := emoji[id]
				if m["guest"] == true {
					e = emoji["guest"]
				}
				v.Crew.Rows = append(v.Crew.Rows, row{Who: agent(id), Emoji: e, Role: str(m["role"]), Stat: str(m["line"]), Tagline: str(m["tagline"]), Pasted: str(m["pasted_line"]), ID: id})
			}
			// Hidden rows the story page fills with a line pasted in the browser.
			shown := map[string]bool{}
			for _, x := range v.Crew.Rows {
				shown[x.ID] = true
			}
			for _, id := range wrapped.Agents {
				if !shown[id] {
					v.Crew.Rows = append(v.Crew.Rows, row{Who: agent(id), Emoji: emoji[id], Role: crewRole(c, id), ID: id, Hidden: true})
				}
				v.Pasteable = append(v.Pasteable, pasteAgent{id, agent(id).Name})
			}
		case "rhythm":
			v.Rhythm.Speaker, v.Rhythm.Quote = agent(c.Speaker), quote(line(c, 0))
			if day := str(c.Vars["busiest_weekday"]); day != "" {
				hour := num(c.Vars["busiest_hour_local"])
				v.Rhythm.Day, v.Rhythm.Hour, v.Rhythm.Month = short(day), wrapped.HourLabel(hour), short(str(c.Vars["busiest_month"]))
				v.Rhythm.Hours = fmt.Sprintf("%d hours", num(c.Vars["total_run_hours"]))
				v.Rhythm.Ticks = make([]bool, 24)
				v.Rhythm.Ticks[hour] = true
			}
		case "persona":
			id := str(c.Vars["persona"])
			v.Persona.Slot = "assets/" + PersonaArtSlot(id)
			v.Persona.Art = art(id, dataURL(PersonaArtSlot(id), "image/svg+xml"))
			v.Persona.Verdict = c.Footnote
			head := line(c, 0) // You're the Raccoon King
			if name, ok := strings.CutPrefix(head, "You're the "); ok {
				v.Persona.Lead, v.Persona.Name = "You're the", name
				v.Persona.Frame = str(c.Vars["callsign"])
			} else {
				v.Persona.Name = head
			}
			v.Persona.Line = line(c, 1)
			v.Persona.Axes, _ = c.Vars["axes"].([]string)
			bars, _ := c.Vars["stat_bars"].([]wrapped.StatBar)
			for _, b := range bars {
				look := statLook[b.Trait]
				ends := wrapped.SpectrumEnds[b.Axis]
				v.Persona.Bars = append(v.Persona.Bars, statBar{b.Trait, b.Level, look.class, b.Axis, ends[0], ends[1], look.icon, b.Fill, b.Marker})
			}
			if badges, ok := c.Vars["badges"].([]wrapped.Badge); ok {
				for _, b := range badges {
					v.Persona.Badges = append(v.Persona.Badges, badge{b.ID, b.Name, b.Perk, b.Tier, badgeIcons[b.ID]})
				}
			}
			v.Persona.Crew = num(c.Vars["agents_with_data"])
		case "models":
			v.Models.Lead, v.Models.Name, v.Models.Tried, v.Models.Footnote = line(c, 0), line(c, 1), line(c, 2), c.Footnote
			agents, _ := c.Vars["agents"].([]wrapped.AgentModels)
			for _, a := range agents {
				m := modelAgent{Who: agent(a.Agent), Per: "by " + a.Per}
				for i, sh := range a.Split {
					color := "#c9c9c9"
					if sh.Model != "others" && i < len(modelColors) {
						color = modelColors[i]
					}
					m.Segs = append(m.Segs, modelSeg{sh.Label, color, sh.Percent})
				}
				v.Models.Agents = append(v.Models.Agents, m)
			}
			if ids, ok := c.Vars["untracked"].([]string); ok {
				for _, id := range ids {
					v.Models.Agents = append(v.Models.Agents, modelAgent{Who: agent(id), Untracked: wrapped.NotTracked})
				}
			}
		case "advice":
			v.Advice.Head, v.Advice.Footnote = line(c, 0), c.Footnote
			tips, _ := c.Vars["tips"].([]map[string]any)
			for _, t := range tips {
				look := tipLook[str(t["card"])]
				v.Advice.Tips = append(v.Advice.Tips, tip{look.label, str(t["takeaway"]), str(t["because"]), look.icon})
			}
			if len(v.Advice.Tips) == 0 {
				v.Advice.Empty = line(c, 1)
			}
		}
	}
	return v
}

// crewRole is the fixed role title of an agent not in the crew rows.
func crewRole(_ wrapped.Card, id string) string {
	return map[string]string{"claude": "The strategist", "codex": "The camera crew", "cursor": "The builders", "grok": "The coordinator",
		"pi": "The scout", "kimi": "The researcher", "agy": "The architect"}[id]
}

// ShareText is the fixed post text: fixed copy and the collector's totals.
func ShareText(r wrapped.Report) string {
	return fmt.Sprintf("My Agents Wrapped %d: I'm the %s. %d sessions with %d agents over %d active days. Made with Fennec.",
		r.Year, r.Persona.Title, r.Total.Sessions, wrapped.CrewSize(r), r.Total.ActiveDays)
}

// Deck renders the story page: one card a screen, a progress bar, tap,
// swipe and arrow keys, a start screen before any sound, and on the last
// card the share and save buttons. Nothing loads from the network; the X
// post page opens only when the person clicks Share.
func Deck(r wrapped.Report, opt Options) ([]byte, error) {
	v := build(r)
	js, _ := assets.ReadFile("assets/story.js")
	v.Story, v.HasPNG, v.HasMusic, v.ShareText, v.Segments, v.JS = true, opt.PNG, opt.Music, ShareText(r), make([]int, len(v.Order)), template.JS(js)
	v.Prompt = PastePrompt()
	v.Name = opt.Name
	if len(opt.SharePNG) > 0 {
		v.SharePNG = "data:image/png;base64," + base64.StdEncoding.EncodeToString(opt.SharePNG)
	}
	var b bytes.Buffer
	err := page.ExecuteTemplate(&b, "deck", v)
	return b.Bytes(), err
}

// Cards is how many cards the deck has, in wrapped.CardOrder.
func Cards(r wrapped.Report) int { return len(r.Cards) }

// Card renders card n (1-based, in the report's order) alone at 1080x1920,
// for screenshots.
func Card(r wrapped.Report, n int) ([]byte, error) {
	if n < 1 || n > len(r.Cards) {
		return nil, fmt.Errorf("no card %d", n)
	}
	v := build(r)
	v.Only = r.Cards[n-1].ID
	var b bytes.Buffer
	err := page.ExecuteTemplate(&b, "single", v)
	return b.Bytes(), err
}
