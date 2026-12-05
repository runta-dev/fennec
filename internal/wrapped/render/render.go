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
	"slices"
	"strings"

	"fennec/internal/wrapped"
)

//go:embed assets/*
var assets embed.FS

// personaTotalsNote is the muted subline under the persona headline; it
// shares the By Agent `.excl` style. Edit the wording here only.
const personaTotalsNote = "Based on available local agent history. Retention varies by agent; totals are lower bounds."

// qrExportCaption puts the "Get your Year with Agents" caption beside the footer QR on
// exported cards. The story page never shows it. Set it to false to drop the
// caption; the QR and the footer layout stay as they are.
var qrExportCaption = true

var page = template.Must(template.New("deck.html.tmpl").Funcs(template.FuncMap{
	"slot":       func(v view, id string) slotOf { return slotOf{v, id} },
	"frame":      frameFor,
	"lowerFirst": lowerFirst,
}).ParseFS(assets, "assets/deck.html.tmpl"))

func dataURL(name, mime string) template.URL {
	data, err := assets.ReadFile("assets/" + name)
	if err != nil {
		return ""
	}
	return template.URL("data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data))
}

var icons = map[string]string{
	"claude":  "claude-color.svg",
	"codex":   "codex-color.svg",
	"cursor":  "cursor.svg",
	"grok":    "xai.svg",
	"grokbot": "grokbot.png",
	"pi":      "pi.svg",
	"kimi":    "kimi.png",
	"agy":     "antigravity.svg",
	"fennec":  "fennec.svg",
}

// fullFitIcons are app-icon PNGs whose rounded frame already fills the canvas
// edge-to-edge (unlike padded macOS-style PNGs such as grokbot.png).
var fullFitIcons = map[string]bool{"kimi": true}

var names = map[string]string{"claude": "Claude", "codex": "Codex", "cursor": "Cursor", "grok": "Grok CLI", "grokbot": "Grok Bot", "pi": "Pi", "kimi": "Kimi", "agy": "Antigravity", "fennec": "Fennec"}

// emoji per crew role, as HTML entities to keep the source ASCII.
var emoji = map[string]template.HTML{"claude": "&#x1F9E0;", "codex": "&#x1F3A5;", "cursor": "&#x1F6E0;&#xFE0F;", "grok": "&#x1F4CB;", "grokbot": "&#x1F916;",
	"pi": "&#x1F9ED;", "kimi": "&#x1F50E;", "agy": "&#x1F4D0;", "guest": "&#x2B50;"}

type who struct {
	Name, Initial string
	Icon          template.URL
	Full, Fit     bool
}

func agent(id string) who {
	name := names[id]
	if name == "" {
		name = id
	}
	w := who{Name: name, Initial: strings.ToUpper(name[:1])}
	if file := icons[id]; file != "" {
		mime := "image/svg+xml"
		if strings.HasSuffix(file, ".png") {
			mime = "image/png"
			w.Full = true
			w.Fit = fullFitIcons[id]
		}
		w.Icon = dataURL(file, mime)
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
	ID        string
	Who       who
	Total     string
	Untracked bool
	Share     int // percent of the counted total, drawn as a bar
}

// frame is what the shared header and footer draw on every card: the
// Fennec mark, the year, the card's number and title, one dot per card,
// and on the story page the controls (pause, save this card's image,
// share). The controls never reach a PNG card.
type frame struct {
	Fennec          template.URL
	Year, Num       int
	ID, Title       string
	Dots            []bool
	Story, Share    bool
	Caption         bool
	PNG             template.URL
	File, ShareText string
	// Zip names the archive of every card's PNG, offered on the last card
	// only, and only when the cards have PNGs.
	Zip  string
	Crew int
	// Lede is the persona kicker box on the export PNG (data-lede).
	Lede string
	// Before is the label shown until the story reveals the card, when it
	// differs from Title: the secret persona's card opens as an ordinary
	// "Your title" so the reveal is the surprise.
	Before string
}

// cardExportName is the Save-image / zip-entry name for one deck card:
// fennec-year-<year>-<NN>-<cardId>.png, with NN the 1-based deck index.
func cardExportName(year, num int, id string) string {
	return fmt.Sprintf("fennec-year-%d-%02d-%s.png", year, num, id)
}

// zipExportName is the Save-all archive name for a year of card PNGs.
func zipExportName(year int) string {
	return fmt.Sprintf("fennec-year-%d-all.zip", year)
}

func frameFor(v view, id, title string) frame {
	f := frame{Fennec: v.Brand.Fennec, Year: v.Year, Num: v.Pos[id], ID: id, Title: title, Story: v.Story,
		Share: id == "persona" || v.ShareEvery, Caption: qrExportCaption && !v.Story, File: cardExportName(v.Year, v.Pos[id], id), ShareText: v.ShareText, Crew: v.Persona.Crew}
	if id == "persona" && v.Persona.Secret {
		f.Before = PersonaLabel
	}
	for i := range v.Order {
		f.Dots = append(f.Dots, i+1 == f.Num)
	}
	if p, ok := v.CardPNG[id]; ok {
		f.PNG = p
		if id == "persona" {
			f.Lede = v.PersonaLede
		}
	}
	if f.Num == len(v.Order) && len(v.CardPNG) > 0 {
		f.Zip = zipExportName(v.Year)
	}
	return f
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
	Trait, Level, Class, Axis, Lean, Word, WordAt string
	Left, Right, Icon                             template.HTML
	Fill, Marker                                  int
}

// leanWord is the short conclusion drawn above the marker: the trait
// itself when the person is far toward one pole, "Mostly {trait}" when
// they lean, and "Balanced" near the cutoff.
func leanWord(b wrapped.StatBar) string {
	switch {
	case b.Fill < wrapped.StrongFill:
		return "Balanced"
	case b.Fill < wrapped.LegendaryFill:
		return "Mostly " + b.Trait
	default:
		return b.Trait
	}
}

// wordAt shifts a marker label inward when the dot sits near an end, so
// "Mostly Night" is not clipped.
func wordAt(marker int) string {
	switch {
	case marker <= 14:
		return "start"
	case marker >= 86:
		return "end"
	}
	return ""
}

// poleLabel is an end of a persona axis: a small emoji plus the pole name.
func poleLabel(name string) template.HTML {
	return template.HTML(poleEmoji[name] + " " + name)
}

// poleEmoji follows the original trait icons from earlier Wrapped
// versions: moon and sun, dagger and shield, bolt and scroll.
var poleEmoji = map[string]string{
	"Night": "&#x1F319;", "Day": "&#x2600;&#xFE0F;",
	"Solo": "&#x1F5E1;&#xFE0F;", "Squad": "&#x1F6E1;&#xFE0F;",
	"Brief": "&#x26A1;", "Chatty": "&#x1F4DC;",
}

// barLean is "left" or "right" when the marker is off-center, else empty
// (balanced: neither pole is bold).
func barLean(marker int) string {
	switch {
	case marker < 50:
		return "left"
	case marker > 50:
		return "right"
	}
	return ""
}

// PersonaLabel is the persona card's section header label, and
// SecretPersonaLabel the same for a year that unlocked the secret persona.
const (
	PersonaLabel       = "Your title"
	SecretPersonaLabel = "Your secret title"
)

// highlight is one persona card highlight: a big orange number, a small emoji,
// and a short playful line.
type highlight struct {
	ID, Display, Line string
	// LineHTML is Line with escaped text and the unit word in <b>.
	LineHTML template.HTML
	Emoji    template.HTML
	// Rare marks a number that unlocked the secret persona; it sparkles.
	Rare bool
}

type signedNote struct {
	ID, Text, Original, Color string
	Who                       who
	X, Y, W, H, Z             int
	Rotate                    float64
	FontPx                    int
}

// skipHintView is one failed-agent row on the greeting card (icon + name +
// error + action). ActionHTML is already escaped; Chip commands are wrapped
// in <code>.
type skipHintView struct {
	Who        who
	Error      string
	ActionHTML template.HTML
}

// skipActionHTML escapes action for the notes card. chip wraps it in <code>.
// No backtick characters are emitted.
func skipActionHTML(action string, chip bool) template.HTML {
	esc := template.HTMLEscapeString(action)
	if chip {
		return template.HTML("<code>" + esc + "</code>")
	}
	return template.HTML(esc)
}

func skipHintViews(skips []wrapped.AskSkip) []skipHintView {
	rows := wrapped.SkipHintRows(skips)
	if len(rows) == 0 {
		return nil
	}
	out := make([]skipHintView, 0, len(rows))
	for _, r := range rows {
		out = append(out, skipHintView{
			Who:        agent(r.Agent),
			Error:      r.Error,
			ActionHTML: skipActionHTML(r.Action, r.Chip),
		})
	}
	return out
}

// highlightHeadline keeps the rendered highlight figure concise so every
// highlight stays on one line across the 3-column grid; the unit word sits
// in the playful line beneath it (except durations like "4h 15m" / "45 min").
func highlightHeadline(id, display string) string {
	// Durations and clock times ("3:47 AM") read whole.
	if id == "longest_focus" || id == "latest_night" || id == "earliest_start" {
		return display
	}
	if head, _, ok := strings.Cut(display, " "); ok && head != "" {
		return head
	}
	return display
}

// highlightEmoji pairs each highlight ID with one small ASCII-encoded emoji.
var highlightEmoji = map[string]template.HTML{
	"total_tokens":            "&#x26A1;",
	"messages":                "&#x1F4AC;",
	"sessions":                "&#x1F4A1;",
	"longest_back_and_forth":  "&#x1F3D3;",
	"longest_focus":           "&#x1F3AF;",
	"busiest_day":             "&#x1F4A5;",
	"longest_streak":          "&#x1F525;",
	"active_days":             "&#x1F4C5;",
	"busiest_day_sessions":    "&#x1F680;",
	"max_concurrent_sessions": "&#x1F939;",
	"agents_used_min_5":       "&#x1F3C6;",
	"agents_used":             "&#x1F916;",
	"models_used":             "&#x1F9E0;",
	"leverage":                "&#x1FA84;",
	"latest_night":            "&#x1F989;",
	"earliest_start":          "&#x1F305;",
	"days_together":           "&#x1F91D;",
}

type modelSeg struct {
	Label, Color string
	Pct          float64
}

type modelPeriod struct {
	Label, Name, Color string
	Missing            bool
}

type modelAgent struct {
	Who       who
	Per       string
	Segs      []modelSeg
	Untracked string
}

type agentBlock struct {
	Who  who
	Segs []modelSeg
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
	"Squad": {"squad", "&#x1F6E1;&#xFE0F;"}, "Solo": {"solo", "&#x1F5E1;&#xFE0F;"},
	"Chatty": {"chatty", "&#x1F4DC;"}, "Brief": {"brief", "&#x26A1;"},
}

// refIcons mark each token comparison.
var refIcons = map[string]template.HTML{"left_pad": "&#x1F9E9;", "bee_movie": "&#x1F41D;", "context_window": "&#x1F9E0;",
	"star_wars": "&#x2728;", "floppy": "&#x1F4BE;", "shakespeare": "&#x1F3AD;", "apollo": "&#x1F680;",
	"britannica": "&#x1F4DA;", "linux_kernel": "&#x1F427;", "wikipedia": "&#x1F310;"}

// modelColors color an agent's split in order; Others is gray.
var modelColors = []string{"#f07818", "#7b4dff", "#18b37e", "#1fb6ff", "#e25c5c", "#c4a000", "#5a6bff", "#d946b5", "#007f86", "#97603c", "#526579", "#9b2547"}

func rankedIDs(r wrapped.Report, c wrapped.Card) []string {
	if ids, ok := c.Vars["ranked_models"].([]string); ok && len(ids) > 0 {
		return ids
	}
	for _, card := range r.Cards {
		if ids, ok := card.Vars["ranked_models"].([]string); ok && len(ids) > 0 {
			return ids
		}
		if ids, ok := card.Vars["models"].([]string); ok && len(ids) > 0 {
			return ids
		}
	}
	return nil
}

func colorFor(model string, seen map[string]string) string {
	if c, ok := seen[model]; ok {
		return c
	}
	c := modelColors[len(seen)%len(modelColors)]
	seen[model] = c
	return c
}

func legendHas(legend []modelSeg, label string) bool {
	for _, s := range legend {
		if s.Label == label {
			return true
		}
	}
	return false
}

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

// PersonaArtFile is where the drawn art for slot id goes when it is present.
// The cover silhouette is committed and always embedded; other generated
// images stay out of git and are embedded only when they exist at build time.
func PersonaArtFile(id string) string { return "persona/art/" + id + ".png" }

// StartArt is the cover art on the start page (the mystery silhouette).
// Without the PNG the start page falls back to the opening art.
const StartArt = "silhouette"

// art is the drawn art for slot id when it was embedded, else fallback.
func art(id string, fallback template.URL) template.URL {
	if u := dataURL(PersonaArtFile(id), "image/png"); u != "" {
		return u
	}
	return fallback
}

// citedText holds a comparison line split around an optional book or work
// title so html/template renders the title inside <cite> with standard
// escaping and no raw HTML construction.
type citedText struct {
	Before, Title, After string
}

func (c citedText) NonEmpty() bool { return c.Before != "" || c.Title != "" || c.After != "" }

func splitTitle(text, title string) citedText {
	if title != "" {
		if before, after, ok := strings.Cut(text, title); ok {
			return citedText{Before: before, Title: title, After: after}
		}
	}
	return citedText{Before: text}
}

func bookTitleFor(text, explicit string) string {
	if explicit != "" {
		return explicit
	}
	for _, b := range wrapped.Books {
		if strings.Contains(text, b.Title) {
			return b.Title
		}
	}
	return ""
}

func tokenRefTitleFor(refID, text string) string {
	for _, ref := range wrapped.TokenRefs {
		if ref.ID == refID {
			return ref.Title
		}
	}
	for _, ref := range wrapped.TokenRefs {
		if ref.Title != "" && strings.Contains(text, ref.Title) {
			return ref.Title
		}
	}
	return ""
}

type view struct {
	CSS       template.CSS
	Brand1    brand
	Brand     brand
	Tag       string
	Opening   template.URL
	Start     template.URL
	Questions []string
	Subs      []string
	// The cover's button, privacy line, Details disclosure and bottom hint.
	CoverButton, CoverPrivacy, CoverDetailsLabel, CoverDetails, CoverHint string
	Sources                                                               string
	// SourceList holds the cover's per-agent paths for the collapsed Details
	// disclosure; empty (a static export) leaves only the one-line Sources.
	SourceList []wrapped.SourcePaths
	Beats      map[string]*wrapped.Beat
	PersonaIDs string
	Words      struct {
		Speaker                           who
		Quote, Count, CountRest, Footnote string
		Book                              citedText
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
		Label, Slot, Verdict, Lead, Name, Line string
		// Who is the dark "<Name>," prefix on the persona lede when the
		// local display name is set; empty means no span (plain "You're the").
		Who        string
		Axes       []string
		Bars       []statBar
		Highlights []highlight
		Note       string
		Crew       int
		// Secret marks the hidden persona's card, which wears its own color.
		Secret bool
	}
	Notes struct {
		Head, Sub, State string
		Notes            []signedNote
		Skips            []skipHintView // one row per AskSkip; HTML only
		Desktop          bool           // closing line says Regenerate, not "rerun fen year"
		Ask              wrapped.Copy
		AskPrompt        []string
	}
	Tokens struct {
		Lead, Head, Unit, Footnote, Tagline string
		RefIcon                             template.HTML
		AtLeast                             bool
		Eq                                  wrapped.Equation
		EqRight                             citedText
		Cols                                int
		Rows                                []tokenRow
	}
	Models struct {
		Lead, Name, Tried, Footnote, TimeHead string
		Agents                                []modelAgent
		Periods                               []modelPeriod
		Legend                                []modelSeg
		Flow                                  template.HTML
	}
	ByAgent struct {
		Name, Style, Hero, Short, Footnote string
		Rows                               []agentBlock
	}
	Advice struct {
		Head, Footnote, Empty string
		Tips                  []tip
	}
	Order      []string
	Pos        map[string]int
	Only       string
	Story      bool
	HasPNG     bool
	HasMusic   bool
	ShareText  string
	SharePNG   string
	CardPNG    map[string]template.URL
	Year       int
	ShareEvery bool
	Segments   []int
	JS         template.JS
	Prompt     string
	Pasteable  []pasteAgent
	Name       string
	// CoverLabel is the start-card eyebrow ("Your year" or "<Name>'s year").
	CoverLabel string
	// PreReveal renders the single persona card as its first story frame:
	// black silhouette and the "You are..." pre-lede (review captures).
	PreReveal bool
	// PersonaLede is the persona kicker's box on the baked export PNG
	// (JSON, 1080x1920 export pixels), so story.js can repaint the typed
	// name over it. Empty when no PNG was measured.
	PersonaLede string
}

// Options shape the story page: whether card PNGs and music.mp3 sit beside
// index.html.
type Options struct {
	PNG, Music bool
	// Name is the name typed on the cover in this run, never a prefill from
	// git or the operating system. It fills the cover name field and
	// personalizes the eyebrow and persona ledes; it stays in the local page
	// and never reaches the JSON report. Blank means no name anywhere.
	Name string
	// SharePNG is the persona card's PNG, embedded so Share can hand
	// the image to the share sheet or the clipboard from a file:// page.
	SharePNG []byte
	// CardPNGs are every card's PNG by card ID, embedded so Save image
	// works from a file:// page on every card.
	CardPNGs map[string][]byte
	// ShareEveryCard puts Share on every card's footer, not only the
	// persona card (option b, for review).
	ShareEveryCard bool
	// Desktop is the page the desktop app generates: the skip rows end with
	// wrapped.SkipDesktopHint instead of "Then rerun fen year", which only
	// makes sense next to a terminal.
	Desktop bool
	// PersonaLede is the kicker box Chrome measured on the persona PNG
	// (see chromeBrowser.measureLede), baked into the persona card's Save
	// and Share buttons as data-lede.
	PersonaLede string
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

// cardSignedNotes reads the greeting card's note layout, typed or decoded
// from JSON.
func cardSignedNotes(v any) []signedNote {
	var layouts []wrapped.NoteLayout
	switch ns := v.(type) {
	case []wrapped.NoteLayout:
		layouts = ns
	case []any:
		for _, item := range ns {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			layouts = append(layouts, wrapped.NoteLayout{
				Agent:  str(m["agent"]),
				Line:   str(m["line"]),
				X:      floatNum(m["x"]),
				Y:      floatNum(m["y"]),
				W:      floatNum(m["w"]),
				H:      floatNum(m["h"]),
				Rotate: floatNum(m["rotate"]),
				Color:  str(m["color"]),
				Z:      int(floatNum(m["z"])),
				FontPx: int(floatNum(m["font_px"])),
			})
		}
	}
	var out []signedNote
	for _, n := range layouts {
		line := wrapped.CleanAgentQuote(n.Line)
		if n.Agent == "" || line == "" {
			continue
		}
		if !slices.Contains(wrapped.NotePalette, n.Color) {
			n.Color = wrapped.NotePalette[0]
		}
		z := n.Z
		if z == 0 {
			z = 1
		}
		fontPx := n.FontPx
		if fontPx <= 0 {
			fontPx = wrapped.FitNoteFontPx(len(layouts), n.W, n.H, len([]rune(line)))
		}
		out = append(out, signedNote{
			ID: n.Agent, Who: agent(n.Agent), Text: line, Original: line, Color: n.Color,
			X: int(math.Round(n.X)), Y: int(math.Round(n.Y)),
			W: int(math.Round(n.W)), H: int(math.Round(n.H)),
			Z: z, Rotate: n.Rotate, FontPx: fontPx,
		})
		if len(out) >= wrapped.MaxAskAgents {
			break
		}
	}
	return out
}

func floatNum(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}

func short(s string) string {
	if len(s) > 3 {
		return s[:3]
	}
	return s
}

func personaFontCSS() template.CSS {
	u := dataURL("fonts/BricolageGrotesque-Bold.woff2", "font/woff2")
	if u == "" {
		return ""
	}
	return template.CSS(`@font-face{font-family:"Bricolage Grotesque";src:url("` + string(u) + `") format("woff2");font-weight:700;font-style:normal;font-display:block}` + "\n")
}

func noteFontCSS() template.CSS {
	u := dataURL("fonts/Caveat-500-Latin.woff", "font/woff")
	if u == "" {
		return ""
	}
	return template.CSS(`@font-face{font-family:"Caveat";src:url("` + string(u) + `") format("woff");font-weight:500;font-style:normal;font-display:block}` + "\n")
}

// footnoteWithCodeHTML splits SkipFootnote-style text on backticks into plain
// and <code> segments. Every segment is HTML-escaped; the result is safe to
// inject as template.HTML. CLI plain text keeps its backticks unchanged.
func footnoteWithCodeHTML(s string) template.HTML {
	if s == "" {
		return ""
	}
	var b strings.Builder
	parts := strings.Split(s, "`")
	for i, part := range parts {
		esc := template.HTMLEscapeString(part)
		if i%2 == 1 {
			b.WriteString("<code>")
			b.WriteString(esc)
			b.WriteString("</code>")
			continue
		}
		b.WriteString(esc)
	}
	return template.HTML(b.String())
}

func build(r wrapped.Report) view {
	css, _ := assets.ReadFile("assets/style.css")
	v := view{CSS: template.CSS(css), Tag: fmt.Sprintf("Year with Agents %d", r.Year), Year: r.Year, CoverLabel: "Your year"}
	fennec := dataURL("fennec.svg", "image/svg+xml")
	v.Brand1 = brand{fennec, "Year with Agents"} // card 1 is the same for everyone: no year
	v.Brand = brand{fennec, v.Tag}
	v.Questions, v.Subs, v.Sources = wrapped.OpeningTitle, wrapped.OpeningLines, wrapped.OpeningSources(wrapped.SourceNames())
	v.CoverButton, v.CoverPrivacy, v.CoverDetailsLabel, v.CoverDetails, v.CoverHint = wrapped.OpeningButton, wrapped.OpeningPrivacy, wrapped.OpeningDetailsLabel, wrapped.OpeningDetails, wrapped.OpeningHint
	v.SourceList = wrapped.SourceList("")
	v.Opening = art("silhouette", dataURL(PersonaArtSlot("silhouette"), "image/svg+xml"))
	v.Start = art(StartArt, v.Opening)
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
			v.Tokens.Lead, v.Tokens.Footnote = line(c, 0), c.Footnote
			head := strings.TrimSuffix(line(c, 1), " tokens.") // "2.4 billion" or "at least 2.4 billion"
			head, v.Tokens.AtLeast = strings.CutPrefix(head, "at least ")
			v.Tokens.Eq = equation(c.Vars["compare_eq"])
			refID := str(c.Vars["compare_ref"])
			v.Tokens.EqRight = splitTitle(v.Tokens.Eq.Right, tokenRefTitleFor(refID, v.Tokens.Eq.Right))
			v.Tokens.RefIcon = refIcons[refID]
			v.Tokens.Tagline = line(c, 3)
			v.Tokens.Head, v.Tokens.Unit = head, "tokens."
			if rows, ok := c.Vars["rows"].([]map[string]any); ok {
				if len(rows) > wrapped.MaxTokenRows {
					rows = rows[:wrapped.MaxTokenRows]
				}
				for _, m := range rows {
					id := str(m["agent"])
					share, _ := m["part_pct"].(int)
					v.Tokens.Rows = append(v.Tokens.Rows, tokenRow{id, agent(id), strings.TrimSuffix(str(m["line"]), " tokens"), m["untracked"] == true, max(share, 2)})
				}
			}
			v.Tokens.Cols = min(max(len(v.Tokens.Rows), 1), 4)
		case "words":
			v.Words.Speaker, v.Words.Quote, v.Words.Footnote = agent(c.Speaker), quote(line(c, 0)), c.Footnote
			v.Words.Count, v.Words.CountRest, _ = strings.Cut(line(c, 1), " ") // "106,232" / "words to me."
			bookLine := line(c, 2)                                             // "That's more than The Hobbit."
			v.Words.Book = splitTitle(bookLine, bookTitleFor(bookLine, str(c.Vars["book"])))
		case "crew":
			v.Crew.Speaker, v.Crew.Quote, v.Crew.Footnote = agent(c.Speaker), quote(line(c, 0)), c.Footnote
			rows, _ := c.Vars["rows"].([]map[string]any)
			if len(rows) > wrapped.MaxCrewRows {
				rows = rows[:wrapped.MaxCrewRows]
			}
			for _, m := range rows {
				id := str(m["agent"])
				e := emoji[id]
				if m["guest"] == true {
					e = emoji["guest"]
				}
				v.Crew.Rows = append(v.Crew.Rows, row{Who: agent(id), Emoji: e, Role: str(m["role"]), Stat: str(m["line"]), Tagline: str(m["tagline"]), Pasted: str(m["pasted_line"]), ID: id})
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
			id := wrapped.CanonicalPersona(str(c.Vars["persona"]))
			v.Persona.Label = PersonaLabel
			v.Persona.Slot = "assets/" + PersonaArtSlot(id)
			v.Persona.Art = art(id, dataURL(PersonaArtSlot(id), "image/svg+xml"))
			if secret := str(c.Vars["rare_persona"]); secret != "" {
				// The secret persona's art; until it is drawn, the mystery silhouette.
				v.Persona.Secret, v.Persona.Label = true, SecretPersonaLabel
				v.Persona.Slot = "assets/" + PersonaArtFile(secret)
				v.Persona.Art = art(secret, v.Start)
			}
			v.Persona.Verdict = c.Footnote
			head := line(c, 0) // You're the Sprinter
			if id != str(c.Vars["persona"]) {
				// A saved card under a retired ID shows the persona that replaced it.
				np := wrapped.PersonaByID(id)
				c.Lines = []string{"You're the " + np.Title, np.Praise}
				head = c.Lines[0]
			}
			if name, ok := strings.CutPrefix(head, "You're the "); ok {
				v.Persona.Lead, v.Persona.Name = "You're the", name
			} else {
				v.Persona.Name = head
			}
			v.Persona.Line = line(c, 1)
			v.Persona.Axes, _ = c.Vars["axes"].([]string)
			bars, _ := c.Vars["stat_bars"].([]wrapped.StatBar)
			for _, b := range bars {
				look := statLook[b.Trait]
				ends := wrapped.SpectrumEnds[b.Axis]
				lean := ""
				if b.Fill >= wrapped.StrongFill {
					lean = barLean(b.Marker)
				}
				v.Persona.Bars = append(v.Persona.Bars, statBar{
					Trait: b.Trait, Level: b.Level, Class: look.class, Axis: b.Axis, Lean: lean,
					Word: leanWord(b), WordAt: wordAt(b.Marker),
					Left: poleLabel(ends[0]), Right: poleLabel(ends[1]), Icon: look.icon, Fill: b.Fill, Marker: b.Marker,
				})
			}
			if hs, ok := c.Vars["highlights"].([]wrapped.Highlight); ok {
				for _, h := range hs {
					if h.Display == "" || h.Line == "" {
						continue
					}
					v.Persona.Highlights = append(v.Persona.Highlights, highlight{ID: h.ID, Display: highlightHeadline(h.ID, h.Display), Line: h.Line, LineHTML: template.HTML(wrapped.CaptionFor(h).HTML()), Emoji: highlightEmoji[h.ID], Rare: h.Rare})
				}
			}
			v.Persona.Note = personaTotalsNote
			v.Persona.Crew = num(c.Vars["agents_with_data"])
		case "notes":
			v.Notes.Head, v.Notes.Sub, v.Notes.State = line(c, 0), line(c, 1), str(c.Vars["state"])
			if v.Notes.State == "notes" {
				v.Notes.Notes = cardSignedNotes(c.Vars["notes"])
			}
			v.Notes.Skips = skipHintViews(r.AskSkipped)
			v.Notes.Ask = wrapped.ConsentCopy()
			v.Notes.AskPrompt = strings.Split(wrapped.AskPrompt, "\n")
		case "models":
			v.Models.Lead, v.Models.Name, v.Models.Tried, v.Models.Footnote = line(c, 0), line(c, 1), line(c, 2), c.Footnote
			if periods, ok := c.Vars["time_periods"].([]wrapped.ModelPeriod); ok && len(periods) > 0 {
				v.Models.TimeHead = str(c.Vars["time_headline"])
				rank := rankedIDs(r, c)
				v.Models.Flow = columnsSVG(periods, rank)
				v.Models.Legend = columnLegend(periods, rank)
				for _, p := range periods {
					v.Models.Periods = append(v.Models.Periods, modelPeriod{Label: p.Label, Name: p.Name, Missing: p.Missing})
				}
			}
		case "models_by_agent":
			v.ByAgent.Name, v.ByAgent.Style, v.ByAgent.Hero, v.ByAgent.Footnote = line(c, 0), line(c, 1), line(c, 2), c.Footnote
			if s, ok := c.Vars["short_note"].(string); ok {
				v.ByAgent.Short = s
			}
			rows, _ := c.Vars["rows"].([]wrapped.AgentModels)
			colors := colorsByRank(rankedIDs(r, c))
			for _, row := range rows {
				block := agentBlock{Who: agent(row.Agent)}
				for _, sh := range visibleModelShares(row.Split, colors) {
					block.Segs = append(block.Segs, modelSeg{Label: sh.Label, Color: colorOf(sh.Model, colors), Pct: sh.Percent})
				}
				v.ByAgent.Rows = append(v.ByAgent.Rows, block)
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
		"grokbot": "The operator", "pi": "The scout", "kimi": "The researcher", "agy": "The architect"}[id]
}

// ShareText is the fixed post text: fixed copy and the collector's totals.
// A year that unlocked the secret persona says so, since that is the news.
func ShareText(r wrapped.Report) string {
	who := "I'm the " + r.Persona.Title
	if r.Persona.Secret != "" {
		who = "I unlocked the secret title, " + r.Persona.Title
	}
	return fmt.Sprintf("My Year with Agents %d: %s. %d sessions with %d agents over %d active days. Made with Fennec.",
		r.Year, who, r.Total.Sessions, wrapped.CrewSize(r), r.Total.ActiveDays)
}

// Deck renders the story page: one card a screen, a progress bar, tap,
// swipe and arrow keys, a start screen before any sound, and on the last
// card the share and save buttons. Nothing loads from the network; the X
// post page opens only when the person clicks Share.
func Deck(r wrapped.Report, opt Options) ([]byte, error) {
	v := build(r)
	v.CSS = noteFontCSS() + personaFontCSS() + v.CSS
	js, _ := assets.ReadFile("assets/story.js")
	v.Story, v.HasPNG, v.HasMusic, v.ShareText, v.Segments, v.JS = true, opt.PNG, opt.Music, ShareText(r), make([]int, len(v.Order)), template.JS(js)
	v.Prompt = PastePrompt()
	applyUserName(&v, opt.Name)
	v.Notes.Desktop = opt.Desktop
	v.PersonaLede = opt.PersonaLede
	if len(opt.SharePNG) > 0 {
		v.SharePNG = "data:image/png;base64," + base64.StdEncoding.EncodeToString(opt.SharePNG)
	}
	v.ShareEvery, v.CardPNG = opt.ShareEveryCard, map[string]template.URL{}
	for id, p := range opt.CardPNGs {
		v.CardPNG[id] = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(p))
	}
	if v.SharePNG != "" && v.CardPNG["persona"] == "" {
		v.CardPNG["persona"] = template.URL(v.SharePNG)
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
	return CardOpts(r, n, Options{})
}

// CardOpts is Card with Options (Name personalizes the persona lede for PNG export).
func CardOpts(r wrapped.Report, n int, opt Options) ([]byte, error) {
	if n < 1 || n > len(r.Cards) {
		return nil, fmt.Errorf("no card %d", n)
	}
	v := build(r)
	applyUserName(&v, opt.Name)
	v.Notes.Desktop = opt.Desktop
	v.Only = r.Cards[n-1].ID
	switch v.Only {
	case "notes":
		v.CSS = noteFontCSS() + v.CSS
	case "persona":
		v.CSS = personaFontCSS() + v.CSS
	}
	var b bytes.Buffer
	err := page.ExecuteTemplate(&b, "single", v)
	return b.Bytes(), err
}

// PersonaPreRevealCard renders the persona card alone at 1080x1920 as the
// story first shows it, before the reveal: black silhouette and the
// "<Name>, you are..." pre-lede ("You are..." when name is blank).
func PersonaPreRevealCard(r wrapped.Report, name string) ([]byte, error) {
	n := personaCard(r)
	if n == 0 {
		return nil, fmt.Errorf("no persona card")
	}
	v := build(r)
	applyUserName(&v, name)
	v.Only, v.PreReveal = "persona", true
	v.CSS = personaFontCSS() + v.CSS
	var b bytes.Buffer
	err := page.ExecuteTemplate(&b, "single", v)
	return b.Bytes(), err
}

// StartCard renders the cover/start screen alone at 1080x1920 with the name
// already applied to the eyebrow, for chrome PNG review captures.
func StartCard(r wrapped.Report, name string) ([]byte, error) {
	v := build(r)
	applyUserName(&v, name)
	v.SourceList = nil // a static cover keeps the one-line summary only
	var b bytes.Buffer
	err := page.ExecuteTemplate(&b, "start_single", v)
	return b.Bytes(), err
}
