package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
	"golang.org/x/text/width"

	"fennec/internal/agent"
	"fennec/internal/byoc"
	"fennec/internal/launcher"
	"fennec/internal/localization"
	uiassets "fennec/native/macos/UI"
)

// The first terminal launch of an agent whose run location is Cloud computer
// shows a consent panel before anything is created in the cloud (FEN-1201).
// Continuing records the agent in cloud-consent.json and the panel does not
// return for it, also after switching to This Mac and back. Raising
// cloudConsentVersion shows it again to everyone, for a material change to
// what the panel says. Scripts and pipes (stdin or stdout not a terminal)
// never see it and are not recorded.
const cloudConsentVersion = 1

type cloudConsentChoice int

const (
	consentContinue cloudConsentChoice = iota
	consentSwitchBack
	consentCancel
)

type cloudConsentState struct {
	Agents map[string]int `json:"agents"`
}

func cloudConsentPath(home string) string {
	return filepath.Join(home, ".config/fennec/cloud-consent.json")
}

func cloudConsentAccepted(home, agentID string) bool {
	var state cloudConsentState
	raw, err := os.ReadFile(cloudConsentPath(home))
	if err != nil || json.Unmarshal(raw, &state) != nil {
		return false
	}
	return state.Agents[agentID] >= cloudConsentVersion
}

func recordCloudConsent(home, agentID string) error {
	path := cloudConsentPath(home)
	var state cloudConsentState
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &state)
	}
	if state.Agents == nil {
		state.Agents = map[string]int{}
	}
	state.Agents[agentID] = cloudConsentVersion
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// consentDeclined ends the launch quietly: the panel already said so.
type consentDeclined struct{}

func (consentDeclined) Error() string { return "cloud launch not started" }
func (consentDeclined) ExitCode() int { return 130 }

// cloudConsentGate runs before a cloud launch from a terminal. It returns nil
// to continue in the cloud. Switching back turns Run in cloud off exactly
// like the menu bar's switch does and replaces this process with the local
// CLI; cancelling returns consentDeclined.
func cloudConsentGate(home, agentID, entry string, args []string) error {
	if os.Getenv("FENNEC_SKIP_CLOUD_CONSENT") == "1" || cloudConsentAccepted(home, agentID) {
		return nil
	}
	local := cloudConsentLocalLauncher(home, agentID, entry, args)
	words := loadCloudConsentCopy(home, agentID, consentUTF8())
	choice := promptCloudConsent(os.Stdin, os.Stdout, words, local != nil)
	switch choice {
	case consentContinue:
		// A consent that can't be saved only means the panel shows again.
		_ = recordCloudConsent(home, agentID)
		return nil
	case consentSwitchBack:
		params := strings.NewReader(fmt.Sprintf(`{"agent":%q,"enabled":false}`, agentID))
		if err := callControl([]string{"takeover.set"}, params, io.Discard); err != nil {
			fmt.Fprintln(os.Stdout, words.gray(words.unsaved))
		} else {
			fmt.Fprintln(os.Stdout, words.gray(words.switched))
		}
		return local()
	default:
		fmt.Fprintln(os.Stdout, words.gray(words.notStarted))
		return consentDeclined{}
	}
}

// cloudConsentLocalLauncher returns how this launch starts on this Mac, or nil
// when the agent's CLI is not installed here (the panel then offers only
// Continue). An entry wrapper already knows its original; a shim resolves it
// as dispatch-agent does.
func cloudConsentLocalLauncher(home, agentID, entry string, args []string) func() error {
	if entry != "" {
		return func() error {
			env, err := launcher.LocalAgentEnvironment(agentID)
			if err != nil {
				return err
			}
			return syscall.Exec(entry, append([]string{entry}, args...), env)
		}
	}
	shims := filepath.Join(home, ".local/share/fennec/shims")
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	if _, _, err := launcher.PrepareLocal(agentID, home, shims, self); err != nil {
		return nil
	}
	return func() error { return launcher.ExecLocal(agentID, args, shims) }
}

// consentUTF8 reports whether the terminal's locale can show the panel's
// box drawing and non-English copy. macOS terminals default to UTF-8 when no
// locale variable is set.
func consentUTF8() bool {
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if value := strings.ToLower(os.Getenv(name)); value != "" {
			return strings.Contains(value, "utf-8") || strings.Contains(value, "utf8")
		}
	}
	return true
}

// consentLocale follows the app language (settings.json, shared by the menu
// bar and the Desktop window), then the system's first preferred language.
func consentLocale(home string) string {
	var prefs struct {
		Language string `json:"language"`
	}
	if raw, err := os.ReadFile(filepath.Join(home, ".config/fennec/settings.json")); err == nil && json.Unmarshal(raw, &prefs) == nil && validAppLanguage(prefs.Language) && prefs.Language != "system" {
		return prefs.Language
	}
	language := strings.ToLower(strings.ReplaceAll(systemPreferredLanguage(), "_", "-"))
	switch {
	case strings.HasPrefix(language, "zh-hant"), strings.HasPrefix(language, "zh-tw"), strings.HasPrefix(language, "zh-hk"), strings.HasPrefix(language, "zh-mo"):
		return "zh-TW"
	case strings.HasPrefix(language, "zh"):
		return "zh-CN"
	case strings.HasPrefix(language, "ja"):
		return "ja"
	case strings.HasPrefix(language, "ko"):
		return "ko"
	case strings.HasPrefix(language, "en-gb"):
		return "en-GB"
	}
	return "en-US"
}

type cloudConsentCopy struct {
	// badge says whose cloud computer it is: Runta Cloud, or Self-hosted with
	// the paired server's host as badgeHost (FEN-1279).
	badge, badgeHost                 string
	title, body, proceed, switchBack string
	pathLabel                        string
	path                             []string
	keys, choose                     string
	switched, unsaved, notStarted    string
	unicode                          bool
	color                            consentColor
}

func loadCloudConsentCopy(home, agentID string, utf8 bool) cloudConsentCopy {
	name := agent.Name(agentID)
	locale := "en-US"
	if utf8 {
		locale = consentLocale(home)
	}
	catalog, _ := localization.Decode(uiassets.Translations)
	text := func(key string) string {
		value := catalog.Text(key, locale)
		return strings.ReplaceAll(value, "{agent}", name)
	}
	hint := text("ui.cloud_consent_switch_back_hint")
	label, _, _ := strings.Cut(hint, "{path}")
	// The hint ends at the menu bar's switch, named with what to do to it
	// (FEN-1258 replaced Run location with the Run in cloud switch).
	turnOff := strings.ReplaceAll(text("ui.cloud_consent_turn_off"), "{name}", text("ui.run_in_cloud"))
	badge, badgeHost := text("ui.cloud_consent_runta_cloud"), ""
	if pairing, err := byoc.Load(home); err == nil {
		badge, badgeHost = text("ui.self_hosted"), pairing.Host
	}
	c := cloudConsentCopy{
		badge:      badge,
		badgeHost:  badgeHost,
		title:      text("ui.cloud_consent_title"),
		body:       text("ui.cloud_consent_body"),
		proceed:    text("ui.cloud_consent_continue"),
		switchBack: text("ui.cloud_consent_switch_back"),
		pathLabel:  label,
		path:       []string{text("ui.cloud_consent_menu_bar"), text("ui.agents"), name, turnOff},
		keys:       text("ui.cloud_consent_keys"),
		choose:     text("ui.cloud_consent_choose"),
		switched:   text("ui.cloud_consent_switched"),
		unsaved:    text("ui.cloud_consent_switch_unsaved"),
		notStarted: text("ui.cloud_consent_not_started"),
		unicode:    utf8,
		color:      detectConsentColor(),
	}
	if !utf8 {
		c.keys = "Up/Down Select | Enter Confirm | Esc Quit"
	}
	return c
}

// consentColor is the terminal's color depth: 0 none, 16, 256 or 24-bit.
type consentColor int

const (
	colorNone consentColor = iota
	color16
	color256
	colorTrue
)

func detectConsentColor() consentColor {
	termName := os.Getenv("TERM")
	if os.Getenv("NO_COLOR") != "" || termName == "dumb" {
		return colorNone
	}
	switch strings.ToLower(os.Getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return colorTrue
	}
	if strings.Contains(termName, "256color") {
		return color256
	}
	return color16
}

// SGR sequences for the panel's roles. The badge and the selected row carry
// their own background and foreground, so they read on dark and light
// terminals alike; the Fennec title is bold in the terminal's own foreground.
func (c consentColor) sgr(role string) string {
	table := map[string][3]string{
		"border": {"33", "38;5;208", "38;2;243;141;37"},
		"brand":  {"1", "1", "1"},
		"badge":  {"44;97", "48;5;75;38;5;16", "48;2;90;169;255;38;2;11;21;38"},
		"select": {"7", "48;5;208;38;5;16", "48;2;243;141;37;38;2;27;18;8"},
		"muted":  {"90", "38;5;245", "38;2;139;139;149"},
	}
	if c == colorNone {
		return ""
	}
	return table[role][c-color16]
}

func (c cloudConsentCopy) paint(role, text string) string {
	code := c.color.sgr(role)
	if code == "" || text == "" {
		return text
	}
	return "\033[" + code + "m" + text + "\033[0m"
}

func (c cloudConsentCopy) gray(text string) string { return c.paint("muted", text) }

func cellWidth(r rune) int {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

func textWidth(text string) int {
	total := 0
	for _, r := range text {
		total += cellWidth(r)
	}
	return total
}

// wrapConsent breaks text at spaces, and between any two wide characters,
// into lines of at most limit columns. Closing punctuation never starts a line.
func wrapConsent(text string, limit int) []string {
	var tokens []string
	for _, word := range strings.Fields(text) {
		current := ""
		for _, r := range word {
			if cellWidth(r) == 2 {
				if current != "" {
					tokens = append(tokens, current)
				}
				tokens = append(tokens, string(r))
				current = ""
				continue
			}
			current += string(r)
		}
		if current != "" {
			tokens = append(tokens, current)
		}
		tokens = append(tokens, " ")
	}
	lines, line := []string{}, ""
	for _, token := range tokens {
		if token == " " {
			if line != "" && !strings.HasSuffix(line, " ") {
				line += " "
			}
			continue
		}
		if strings.TrimSpace(line) == "" || textWidth(line+token) <= limit || strings.ContainsAny(token, "，。：；、）！？") {
			line += token
			continue
		}
		lines = append(lines, strings.TrimRight(line, " "))
		line = token
	}
	if strings.TrimSpace(line) != "" {
		lines = append(lines, strings.TrimRight(line, " "))
	}
	return lines
}

// wrapConsentPath breaks the switch-back hint only between path segments,
// after the separator.
func wrapConsentPath(label string, parts []string, separator string, limit int) []string {
	lines, line := []string{}, label
	for i, part := range parts {
		piece := part
		if i < len(parts)-1 {
			piece += separator
		}
		if strings.TrimSpace(line) != "" && textWidth(line)+textWidth(strings.TrimRight(piece, " ")) > limit {
			lines = append(lines, strings.TrimRight(line, " "))
			line = piece
			continue
		}
		line += piece
	}
	return append(lines, strings.TrimRight(line, " "))
}

// The panel needs 34 columns; narrower terminals and TERM=dumb get the plain
// numbered prompt.
const consentMinColumns = 34

// consentPanelWidth is 78 columns, widened so the switch-back hint stays on
// one line when the terminal has room for it (a long agent name such as
// Codex CLI needs more). The panel is indented one column when it fits with
// the indent; otherwise it takes columns-1 and the hint wraps at the
// separators.
func consentPanelWidth(c cloudConsentCopy, separator string, columns int) (int, string) {
	panel := max(78, textWidth(c.pathLabel+strings.Join(c.path, separator))+6)
	if panel+2 <= columns {
		return panel, " "
	}
	return min(panel, columns-1), ""
}

// renderCloudConsent draws the panel for a terminal columns wide: at most 78
// columns, indented one column when the terminal has room for it. An empty
// row comes first, so the title bar is not pressed against the shell prompt
// (user@host) above it (FEN-1279).
func renderCloudConsent(c cloudConsentCopy, columns, selected int, local bool) []string {
	topLeft, topRight, bottomLeft, bottomRight, line, side, pointer, separator := "╭", "╮", "╰", "╯", "─", "│", "›", " › "
	if !c.unicode {
		topLeft, topRight, bottomLeft, bottomRight, line, side, pointer, separator = "+", "+", "+", "+", "-", "|", ">", " > "
	}
	panel, indent := consentPanelWidth(c, separator, columns)
	inner := panel - 2
	textLimit := inner - 4
	colored := c.color != colorNone
	border := func(text string) string { return c.paint("border", text) }
	left, title, tail := topLeft+line+" ", "Fennec", " "+line+topRight
	// The badge with the self-hosted server's host, then without it; a badge
	// that still doesn't fit a narrow top border is left out.
	labels := []string{c.badge}
	if c.badgeHost != "" {
		dot := " · "
		if !c.unicode {
			dot = " - "
		}
		labels = []string{c.badge + dot + c.badgeHost, c.badge}
	}
	badge, fill := "", max(1, panel-textWidth(left)-textWidth(title)-textWidth(tail)-2)
	for _, label := range labels {
		candidate := "[" + label + "]"
		if colored {
			candidate = " " + label + " "
		}
		// Keep at least four border cells between the title and the badge.
		if room := panel - textWidth(left) - textWidth(title) - 1 - textWidth(candidate) - textWidth(tail) - 1; room >= 4 {
			badge, fill = candidate, room
			break
		}
	}
	rows := []string{"", indent + border(left) + c.paint("brand", title) + border(" "+strings.Repeat(line, fill)+" ") + c.paint("badge", badge) + border(tail)}
	row := func(content string, used int, lead string) string {
		pad := inner - textWidth(lead) - used
		if pad < 0 {
			pad = 0
		}
		return indent + border(side) + lead + content + strings.Repeat(" ", pad) + border(side)
	}
	blank := row("", 0, "  ")
	rows = append(rows, blank)
	for _, text := range wrapConsent(c.title, textLimit) {
		rows = append(rows, row(text, textWidth(text), "  "))
	}
	for _, text := range wrapConsent(c.body, textLimit) {
		rows = append(rows, row(c.gray(text), textWidth(text), "  "))
	}
	rows = append(rows, blank)
	options := []string{c.proceed}
	if local {
		options = append(options, c.switchBack)
	}
	for i, option := range options {
		switch {
		case i == selected && colored:
			bar := " " + pointer + " " + option
			bar += strings.Repeat(" ", max(0, textLimit+1-textWidth(bar)))
			rows = append(rows, row(c.paint("select", bar), textWidth(bar), " "))
		case i == selected:
			text := pointer + " " + option
			rows = append(rows, row(text, textWidth(text), "  "))
		default:
			rows = append(rows, row("  "+option, 2+textWidth(option), "  "))
		}
	}
	rows = append(rows, blank)
	for _, text := range wrapConsentPath(c.pathLabel, c.path, separator, textLimit) {
		rows = append(rows, row(c.gray(text), textWidth(text), "  "))
	}
	rows = append(rows, indent+border(bottomLeft+strings.Repeat(line, panel-2)+bottomRight))
	for _, text := range wrapConsent(c.keys, panel-1) {
		rows = append(rows, indent+" "+c.gray(text))
	}
	return rows
}

// visibleRows is how many terminal rows lines occupy at columns, so a redraw
// after the window narrowed still erases the whole previous panel.
func visibleRows(lines []string, columns int) int {
	if columns < 1 {
		return len(lines)
	}
	total := 0
	for _, line := range lines {
		cells := textWidth(stripSGR(line))
		total += max(1, (cells+columns-1)/columns)
	}
	return total
}

func stripSGR(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == 0x1b && i+1 < len(text) && text[i+1] == '[' {
			j := i + 2
			for j < len(text) && (text[j] < 0x40 || text[j] > 0x7e) {
				j++
			}
			i = j
			continue
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// promptCloudConsent shows the panel and waits for a choice. Without a usable
// terminal it falls back to the plain numbered prompt.
func promptCloudConsent(input, output *os.File, c cloudConsentCopy, local bool) cloudConsentChoice {
	columns, _, err := term.GetSize(int(output.Fd()))
	if err != nil || columns < consentMinColumns || os.Getenv("TERM") == "dumb" {
		return plainCloudConsent(input, output, c, local)
	}
	saved, err := term.MakeRaw(int(input.Fd()))
	if err != nil {
		return plainCloudConsent(input, output, c, local)
	}
	defer term.Restore(int(input.Fd()), saved)
	fmt.Fprint(output, "\033[?25l")
	defer fmt.Fprint(output, "\033[?25h")

	selected, count := 0, 1
	if local {
		count = 2
	}
	var drawn []string
	draw := func() {
		if len(drawn) > 0 {
			eraseConsent(output, drawn, columns)
		}
		drawn = renderCloudConsent(c, columns, selected, local)
		fmt.Fprint(output, strings.Join(drawn, "\r\n"))
	}
	draw()

	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	defer signal.Stop(resized)
	finish := func(choice cloudConsentChoice) cloudConsentChoice {
		eraseConsent(output, drawn, columns)
		return choice
	}
	// Reads happen only when poll says a key is waiting: a reader left
	// blocked after the panel closes would take the agent's first keystroke.
	buffer := make([]byte, 64)
	for {
		select {
		case <-resized:
			if now, _, err := term.GetSize(int(output.Fd())); err == nil {
				eraseConsent(output, drawn, now)
				drawn, columns = nil, now
				if columns < consentMinColumns {
					term.Restore(int(input.Fd()), saved)
					fmt.Fprint(output, "\033[?25h")
					return plainCloudConsent(input, output, c, local)
				}
				draw()
			}
			continue
		default:
		}
		events := []unix.PollFd{{Fd: int32(input.Fd()), Events: unix.POLLIN}}
		if n, err := unix.Poll(events, 100); err != nil && !errors.Is(err, unix.EINTR) {
			return finish(consentCancel)
		} else if n <= 0 {
			continue
		}
		n, err := input.Read(buffer)
		if err != nil || n == 0 {
			return finish(consentCancel)
		}
		switch string(buffer[:n]) {
		case "\x1b[A", "\x1bOA", "k":
			selected = (selected + count - 1) % count
			draw()
		case "\x1b[B", "\x1bOB", "j", "\t":
			selected = (selected + 1) % count
			draw()
		case "\r", "\n":
			if selected == 1 {
				return finish(consentSwitchBack)
			}
			return finish(consentContinue)
		case "1":
			return finish(consentContinue)
		case "2":
			if local {
				return finish(consentSwitchBack)
			}
		case "\x1b", "\x03", "\x04", "q":
			return finish(consentCancel)
		}
	}
}

// eraseConsent moves to the panel's first row and clears to the end of the
// screen, so the agent's own interface starts where the panel was.
func eraseConsent(output io.Writer, lines []string, columns int) {
	rows := visibleRows(lines, columns)
	if rows > 1 {
		fmt.Fprintf(output, "\r\033[%dA", rows-1)
	}
	fmt.Fprint(output, "\r\033[J")
}

// plainCloudConsent is the panel as plain lines and a numbered prompt: 1 or
// Enter continues, 2 switches back, q or end of input quits.
func plainCloudConsent(input, output *os.File, c cloudConsentCopy, local bool) cloudConsentChoice {
	separator := " › "
	if !c.unicode {
		separator = " > "
	}
	fmt.Fprintln(output, c.title)
	fmt.Fprintln(output, c.body)
	fmt.Fprintln(output, c.pathLabel+strings.Join(c.path, separator))
	fmt.Fprintln(output)
	fmt.Fprintln(output, "  1) "+c.proceed)
	if local {
		fmt.Fprintln(output, "  2) "+c.switchBack)
	}
	for {
		fmt.Fprint(output, c.choose+": ")
		answer, err := readConsentLine(input)
		switch strings.TrimSpace(answer) {
		case "", "1":
			if err != nil && strings.TrimSpace(answer) == "" {
				fmt.Fprintln(output)
				return consentCancel
			}
			return consentContinue
		case "2":
			if local {
				return consentSwitchBack
			}
		case "q", "Q":
			return consentCancel
		}
		if err != nil {
			fmt.Fprintln(output)
			return consentCancel
		}
	}
}

// readConsentLine reads one line a byte at a time, so nothing typed after it
// is taken from the agent that starts next.
func readConsentLine(input io.Reader) (string, error) {
	var line []byte
	one := make([]byte, 1)
	for {
		n, err := input.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				return string(line), nil
			}
			line = append(line, one[0])
		}
		if err != nil {
			return string(line), err
		}
	}
}
