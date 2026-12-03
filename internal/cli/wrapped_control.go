package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"fennec/internal/control"
	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
)

// wrappedRunner is the panel's way into Agents Wrapped. wrapped.open needs
// the required consent, reads the local logs once and keeps the report;
// wrapped.ask asks the agents with that report and re-renders the page in
// place, so only the greeting card changes and no log is read again.
type wrappedRunner struct {
	mu     sync.Mutex
	io     wrappedIO
	report *wrapped.Report
	flags  wrappedFlags
}

func newWrappedRunner(home string) *wrappedRunner {
	cache, _ := os.UserCacheDir()
	return &wrappedRunner{io: wrappedIO{
		stdout: io.Discard, stderr: io.Discard, home: home, cacheDir: cache, getenv: os.Getenv, goos: runtime.GOOS,
		open: openInBrowser, now: time.Now, chrome: render.FindChrome, writeDeck: render.Write,
		collect: wrapped.Collect, detect: wrapped.Detect, displayName: render.DisplayName,
		askTimeout:   defaultAskAgentTimeout,
		resolveAgent: func(agent string) bool { return localAgentAvailable(agent, home, os.Getenv) },
		askAgent:     runLocalAgentAsk,
	}}
}

func registerWrappedControl(handlers map[string]control.Handler, home string) {
	r := newWrappedRunner(home)
	handlers["wrapped.copy"] = func(context.Context, json.RawMessage) (any, error) { return wrapped.ConsentCopy(), nil }
	handlers["wrapped.open"] = r.open
	handlers["wrapped.ask"] = r.ask
}

type wrappedResult struct {
	Path  string `json:"path"`
	Notes string `json:"notes"`
}

func (r *wrappedRunner) open(ctx context.Context, raw json.RawMessage) (any, error) {
	var req struct {
		ReadConsent bool `json:"read_consent"`
		AskAgents   bool `json:"ask_agents"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &req) != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: "Invalid request"}
	}
	if !req.ReadConsent {
		return nil, &control.Fault{Code: "consent_required", Message: "Agents Wrapped needs your consent to read local logs"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.io.detect(r.io.home)) == 0 {
		return nil, &control.Fault{Code: "no_history", Message: "No agent history found on this computer"}
	}
	f := wrappedFlags{year: r.io.now().Year()}
	report := r.io.collect(r.io.home, wrapped.Options{Year: f.year, Location: time.Local})
	if len(report.Agents) == 0 {
		return nil, &control.Fault{Code: "no_activity", Message: "No agent activity found this year"}
	}
	if req.AskAgents {
		askLocalAgents(&report, r.io)
	}
	r.report, r.flags = &report, f
	return r.write(ctx)
}

func (r *wrappedRunner) ask(ctx context.Context, _ json.RawMessage) (any, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.report == nil {
		return nil, &control.Fault{Code: "not_open", Message: "Open your Agents Wrapped first"}
	}
	askLocalAgents(r.report, r.io)
	return r.write(ctx)
}

func (r *wrappedRunner) write(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := writeWrapped(*r.report, r.flags, r.io)
	if err != nil {
		return nil, err
	}
	page := filepath.Join(dir, "index.html")
	_ = r.io.open(page)
	return wrappedResult{Path: page, Notes: notesState(*r.report)}, nil
}

func notesState(r wrapped.Report) string {
	for _, c := range r.Cards {
		if c.ID == "notes" {
			s, _ := c.Vars["state"].(string)
			return s
		}
	}
	return ""
}
