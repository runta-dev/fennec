package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
)

func namedReport(now time.Time) wrapped.Report {
	r := wrapped.Report{Year: 2026, Persona: wrapped.PersonaResult{Persona: "conductor", Title: "Conductor"},
		Total: wrapped.Stats{Sessions: 200, ActiveDays: 40, MessagesFromMe: 900, WordsFromMe: 12000},
		Agents: map[string]wrapped.Stats{
			"claude": {Sessions: 40, Tokens: &wrapped.Tokens{Total: 5000}, LastUsed: now},
			"codex":  {Sessions: 20, Tokens: &wrapped.Tokens{Total: 3000}, LastUsed: now},
		}}
	_ = r.ApplyPasted(nil)
	return r
}

func postName(t *testing.T, target, host, origin, site, ctype, body string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if site != "" {
		req.Header.Set("Sec-Fetch-Site", site)
	}
	req.Header.Set("Content-Type", ctype)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// The cover is served on 127.0.0.1 under a random path; only a same-origin
// JSON POST with the exact Host and Origin hands the name back, once, and
// the server is gone when the run goes on.
func TestServeCoverNameTakesOneSameOriginPost(t *testing.T) {
	var page string
	open := func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(u.Host, "127.0.0.1:") || !strings.HasPrefix(u.Path, "/c/") || len(u.Path) != len("/c/")+32+1 {
			t.Fatalf("cover URL %q", raw)
		}
		origin := "http://" + u.Host
		res, err := http.Get(raw)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		page = string(body)
		if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Security-Policy"), "connect-src 'self'") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("cover GET %d %v", res.StatusCode, res.Header)
		}
		if res, err := http.Get(origin + "/c/" + strings.Repeat("0", 32) + "/"); err != nil || res.StatusCode != 404 {
			t.Fatalf("a guessed path must 404: %v", res)
		}
		name := raw + "name"
		js := "application/json"
		for _, bad := range []struct {
			host, origin, site, ctype, body string
			want                            int
		}{
			{"localhost:" + u.Port(), origin, "same-origin", js, `{"name":"Evil"}`, 403},
			{"", "", "", js, `{"name":"Evil"}`, 403},
			{"", "null", "same-origin", js, `{"name":"Evil"}`, 403},
			{"", "http://evil.example", "cross-site", js, `{"name":"Evil"}`, 403},
			{"", origin, "cross-site", js, `{"name":"Evil"}`, 403},
			{"", origin, "same-origin", "text/plain", `{"name":"Evil"}`, 415},
			{"", origin, "same-origin", js, `{"name":"` + strings.Repeat("x", 5000) + `"}`, 400},
		} {
			if got := postName(t, name, bad.host, bad.origin, bad.site, bad.ctype, bad.body); got != bad.want {
				t.Fatalf("%+v: status %d, want %d", bad, got, bad.want)
			}
		}
		if got := postName(t, name, "", origin, "same-origin", js, `{"name":"  Ke \n Fan\u0007 "}`); got != 204 {
			t.Fatalf("good POST %d", got)
		}
		if got := postName(t, name, "", origin, "same-origin", js, `{"name":"Second"}`); got != 204 {
			t.Fatalf("second POST %d", got)
		}
		return nil
	}
	got := serveCoverName(namedReport(time.Now()), open, 5*time.Second)
	if got != "Ke Fan" {
		t.Fatalf("name %q", got)
	}
	if !strings.Contains(page, `<input id="nm" value=""`) || !strings.Contains(page, `fetch('name'`) {
		t.Fatal("cover page must start empty and post back")
	}
}

// Blank, a cover that never answers and a browser that will not open all
// go on at once with no name.
func TestServeCoverNameBlankTimeoutOpenError(t *testing.T) {
	r := namedReport(time.Now())
	blank := func(raw string) error {
		u, _ := url.Parse(raw)
		if got := postName(t, raw+"name", "", "http://"+u.Host, "same-origin", "application/json", `{"name":"   "}`); got != 204 {
			t.Fatalf("blank POST %d", got)
		}
		return nil
	}
	if got := serveCoverName(r, blank, 5*time.Second); got != "" {
		t.Fatalf("blank: %q", got)
	}
	start := time.Now()
	if got := serveCoverName(r, func(string) error { return nil }, 50*time.Millisecond); got != "" || time.Since(start) > 3*time.Second {
		t.Fatalf("timeout: %q after %v", got, time.Since(start))
	}
	start = time.Now()
	if got := serveCoverName(r, func(string) error { return os.ErrNotExist }, time.Hour); got != "" || time.Since(start) > 3*time.Second {
		t.Fatalf("open error: %q after %v", got, time.Since(start))
	}
	if cleanCoverName(strings.Repeat("y", 80)) != strings.Repeat("y", coverNameRunes) {
		t.Fatal("name not capped")
	}
}

// Only a run that opens the page asks on the cover, and it asks before the
// agents and before the cards. --json, --no-open, SSH and non-terminal runs
// never wait.
func TestWrappedCoverNameOnlyWhenPageOpens(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  []string
		input string
		tty   bool
		env   map[string]string
	}{
		{"json", []string{"--json", "--yes"}, "", true, nil},
		{"no-open", []string{"--no-open"}, "y\nn\n", true, nil},
		{"ssh", nil, "y\nn\n", true, map[string]string{"SSH_CONNECTION": "1"}},
		{"non-terminal", []string{"--yes"}, "", false, nil},
	} {
		f := newAskFake(t, tc.input, tc.tty)
		f.io.getenv = func(k string) string { return tc.env[k] }
		f.io.coverName = func(wrapped.Report, func(string) error) string {
			t.Fatalf("%s: asked on the cover", tc.name)
			return ""
		}
		if err := runWrapped(tc.args, f.io); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if strings.Contains(f.stderr.String(), coverNameWaitLine) {
			t.Fatalf("%s: wait line printed", tc.name)
		}
	}

	f := newAskFake(t, "y\ny\n", true)
	var steps []string
	f.io.coverName = func(_ wrapped.Report, open func(string) error) string {
		steps = append(steps, "cover")
		if err := open("http://127.0.0.1:1/c/x/"); err != nil {
			t.Fatal(err)
		}
		return "Ke"
	}
	ask := f.io.askAgent
	f.io.askAgent = func(ctx context.Context, agent, prompt string) (string, error) {
		steps = append(steps, "ask")
		return ask(ctx, agent, prompt)
	}
	write := f.io.writeDeck
	f.io.writeDeck = func(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
		steps = append(steps, "write:"+name)
		return write(r, dir, chrome, name, log)
	}
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	if len(steps) < 3 || steps[0] != "cover" || steps[1] != "ask" || steps[len(steps)-1] != "write:Ke" {
		t.Fatalf("steps %v", steps)
	}
	if !strings.Contains(f.stderr.String(), coverNameWaitLine) || !strings.Contains(coverNameWaitLine, "this device") {
		t.Fatalf("stderr %q", f.stderr.String())
	}
	if len(f.opened) != 2 || f.opened[0] != "http://127.0.0.1:1/c/x/" || !strings.HasSuffix(f.opened[1], "index.html") {
		t.Fatalf("opened %v", f.opened)
	}
}

// Desktop: the cover name is taken between collect and ask, with a label on
// the existing status and heartbeats; ask gets AskPrompt alone; the cards
// and a later wrapped.ask re-render get the name; the status and the launch
// log never carry it.
func TestWrappedRunnerTakesCoverNameBeforeAskAndRender(t *testing.T) {
	const typed = "Fixture Typed"
	f := newAskFake(t, "", false)
	var names []string
	write := f.io.writeDeck
	f.io.writeDeck = func(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
		names = append(names, name)
		return write(r, dir, chrome, name, log)
	}
	waiting, release := make(chan struct{}), make(chan struct{})
	f.io.coverName = func(wrapped.Report, func(string) error) string {
		close(waiting)
		<-release
		return typed
	}
	logPath := filepath.Join(t.TempDir(), "wrapped-launch.log")
	r := &wrappedRunner{io: f.io, logPath: logPath, now: time.Now}
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":true}`)); err != nil {
		t.Fatal(err)
	}
	<-waiting
	view := r.snapshot()
	if view.State != "running" || view.Stage != wrapped.StageCollect || view.StageLabel != coverNameLabel || len(f.prompts) != 0 || len(names) != 0 {
		t.Fatalf("while waiting: %+v prompts=%d decks=%d", view, len(f.prompts), len(names))
	}
	close(release)
	view = waitWrappedJob(r, 5*time.Second)
	if view.State != "done" {
		t.Fatalf("run: %+v", view)
	}
	if len(f.prompts) == 0 {
		t.Fatal("no agent was asked")
	}
	for _, p := range f.prompts {
		if p != wrapped.AskPrompt {
			t.Fatalf("prompt %q", p)
		}
	}
	if _, err := r.ask(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != typed || names[1] != typed {
		t.Fatalf("deck names %q", names)
	}
	status, _ := json.Marshal(r.snapshot())
	var logData []byte
	for deadline := time.Now().Add(5 * time.Second); len(logData) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		logData, _ = os.ReadFile(logPath)
	}
	if bytes.Contains(status, []byte(typed)) || bytes.Contains(logData, []byte(typed)) || len(logData) == 0 {
		t.Fatalf("name in status or launch log: %s / %s", status, logData)
	}
}

// With nothing typed on the cover, a name git or the operating system knows
// shows up nowhere: page, cards, share text, prompt, terminal or JSON.
func TestWrappedBlankCoverNameLeaksNoSystemName(t *testing.T) {
	const sys = "Fixture Gitname"
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[user]\n\tname = "+sys+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if out, err := exec.Command("git", "config", "--global", "user.name").Output(); err == nil && strings.TrimSpace(string(out)) != sys {
		t.Fatalf("fixture git name not visible to git: %q", out)
	}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	f := newAskFake(t, "y\ny\n", true)
	f.io.now = func() time.Time { return now }
	f.io.collect = func(string, wrapped.Options) wrapped.Report { return namedReport(now) }
	f.io.coverName = func(wrapped.Report, func(string) error) string { return "" }
	var decks []wrapped.Report
	var names []string
	f.io.writeDeck = func(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
		decks, names = append(decks, r), append(names, name)
		return render.Write(r, dir, chrome, name, log)
	}
	if err := runWrapped(nil, f.io); err != nil {
		t.Fatal(err)
	}
	if len(decks) != 1 || names[0] != "" {
		t.Fatalf("deck names %q", names)
	}
	page, err := os.ReadFile(filepath.Join(f.io.cacheDir, "fennec", "wrapped", "2026", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{"page": string(page), "share": render.ShareText(decks[0]), "terminal": f.stdout.String() + f.stderr.String()}
	for i, p := range f.prompts {
		if p != wrapped.AskPrompt {
			t.Fatalf("prompt %d is not AskPrompt", i)
		}
		outputs["prompt"] += p
	}
	for n := 1; n <= render.Cards(decks[0]); n++ {
		card, err := render.CardOpts(decks[0], n, render.Options{Name: names[0]})
		if err != nil {
			t.Fatal(err)
		}
		outputs["card"] += string(card)
	}
	pre, err := render.PersonaPreRevealCard(decks[0], names[0])
	if err != nil {
		t.Fatal(err)
	}
	outputs["pre-reveal"] = string(pre)
	j := newAskFake(t, "", true)
	j.io.collect = f.io.collect
	if err := runWrapped([]string{"--json", "--yes"}, j.io); err != nil {
		t.Fatal(err)
	}
	outputs["json"] = j.stdout.String()
	for what, out := range outputs {
		if strings.Contains(out, sys) || strings.Contains(out, "Gitname") {
			t.Errorf("%s carries the system name", what)
		}
	}
	html := string(page)
	for _, want := range []string{`<input id="nm" value=""`, `<div class="label">Your year</div>`, `<span class="pre-lede">You are&hellip;</span>`, `<span class="rev-lede">You&#39;re the</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("blank page lacks %q", want)
		}
	}
}
