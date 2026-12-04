package owner

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"fennec/internal/board"
)

// A one-shot recheck as a script (FEN-458): it fires once a day has passed
// and retires itself.
const recheckArgs = `{"action":"create","name":"nr-1-recheck","title":"Recheck NR-1 tomorrow","what":"Looks at NR-1 once more a day later",
	"run":"[ $(( $(date +%s) - FENNEC_TRIGGER_SINCE )) -ge 86400 ] && { echo 'FIRE time to recheck NR-1'; echo 'RETIRE rechecked'; }; exit 0",
	"every":"1h","note":"check the nightly build",
	"why":"The fix can only be judged after tonight's build.","expect":"once, tomorrow"}`

func TestWatcherToolStartsAtOnceAndRespectsStops(t *testing.T) {
	s, p := setup(t)
	if _, err := s.CreateRequest(p.ID, "jordanlee", "Nightly build", "Fix it."); err != nil {
		t.Fatal(err)
	}
	seen := 0
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID, Seen: &seen}
	out, err := tools.Call("watcher", json.RawMessage(recheckArgs))
	if err != nil || !strings.Contains(out, "Monitor nr-1-recheck added") || !strings.Contains(out, "configured timing and conditions") {
		t.Fatalf("create = %q, %v", out, err)
	}
	c, _ := s.Main(p.ID)
	m := c.Messages[len(c.Messages)-1]
	if !m.Agent || m.Proposal == nil || m.Proposal.State != board.ProposalStarted || m.Body != "The fix can only be judged after tonight's build." ||
		m.Proposal.Watcher.Every.String() != "1h" || m.Proposal.Watcher.Watch.Kind != board.WatchScript || m.Proposal.Watcher.Wake.Note != "check the nightly build" {
		t.Fatalf("notice %+v %+v", m, m.Proposal)
	}
	f, _ := s.Watchers(p.ID)
	if len(f.Active()) != 1 {
		t.Fatal("not started at once")
	}
	// Stopped: the same idea is refused, with the person's reason.
	s.DecideWatcher(p.ID, m.ID, board.DecideStop, "jordanlee", "I check builds myself")
	again := strings.Replace(recheckArgs, "nr-1-recheck", "nr-1-again", 1)
	if _, err := tools.Call("watcher", json.RawMessage(again)); err == nil || !strings.Contains(err.Error(), "stopped") || !strings.Contains(err.Error(), "I check builds myself") {
		t.Fatalf("a stopped idea started again: %v", err)
	}
	if _, err := tools.Call("watcher", json.RawMessage(`{"action":"reason","proposal":999,"text":"x"}`)); err == nil {
		t.Fatal("a reason for a notice that does not exist")
	}
	out, err = tools.Call("watcher", json.RawMessage(fmt.Sprintf(`{"action":"reason","proposal":%d,"text":"Builds fail loudly anyway"}`, m.ID)))
	if err != nil || !strings.Contains(out, "Saved") {
		t.Fatalf("reason = %q, %v", out, err)
	}
	list, _ := tools.Call("watcher", json.RawMessage(`{"action":"list"}`))
	if !strings.Contains(list, "Watchers the person stopped") || !strings.Contains(list, "stopped Recheck NR-1") || !strings.Contains(list, "Builds fail loudly anyway") {
		t.Fatal(list)
	}
	if strings.Contains(list, "Low-risk") {
		t.Fatal(list)
	}
}

func TestWatcherToolRefusesOtherProjectsAndBadDeclarations(t *testing.T) {
	s, p := setup(t)
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
	for _, args := range []string{
		strings.Replace(recheckArgs, `"every":"1h"`, `"every":"30s"`, 1),
		strings.Replace(recheckArgs, `"run":`, `"files":{"../x.sh":"#!/bin/sh"},"run":`, 1),
		strings.Replace(recheckArgs, `"run":`, `"files":{"a.py":"print(1)","b.py":"print(2)"},"bogus":`, 1),
		`{"action":"create","name":"x","title":"X","files":{"a.py":"print(1)"},"why":"y"}`, // one file, no #! and no run
		`{"action":"create","name":"x","title":"X","why":"y"}`,                             // no script at all
		strings.Replace(recheckArgs, `"why":"The fix can only be judged after tonight's build.",`, ``, 1),
	} {
		if out, err := tools.Call("watcher", json.RawMessage(args)); err == nil {
			t.Fatalf("accepted %s: %s", args, out)
		}
	}
}

func TestWatcherToolChangesStillNeedACard(t *testing.T) {
	s, p := setup(t)
	s.CreateRequest(p.ID, "jordanlee", "Nightly build", "Fix it.")
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
	if _, err := tools.Call("watcher", json.RawMessage(recheckArgs)); err != nil {
		t.Fatal(err)
	}
	// Words change at once; what it does needs a card.
	out, err := tools.Call("watcher", json.RawMessage(`{"action":"update","name":"nr-1-recheck","title":"Recheck NR-1 after the build"}`))
	if err != nil || !strings.Contains(out, "no approval needed") {
		t.Fatalf("update words = %q, %v", out, err)
	}
	out, err = tools.Call("watcher", json.RawMessage(`{"action":"update","name":"nr-1-recheck","every":"12h","why":"Twice a day is safer."}`))
	if err != nil || !strings.Contains(out, "Proposal card") {
		t.Fatalf("update cadence = %q, %v", out, err)
	}
	out, err = tools.Call("watcher", json.RawMessage(`{"action":"update","name":"nr-1-recheck","run":"echo FIRE now","why":"Sooner."}`))
	if err != nil || !strings.Contains(out, "Proposal card") {
		t.Fatalf("update cadence = %q, %v", out, err)
	}
	f, _ := s.Watchers(p.ID)
	if w := f.Find("nr-1-recheck"); w.Title != "Recheck NR-1 after the build" || w.Every.String() != "1h" || strings.Contains(w.Watch.Run, "FIRE now") {
		t.Fatalf("%+v", w)
	}
	out, err = tools.Call("watcher", json.RawMessage(`{"action":"retire","name":"nr-1-recheck","why":"Not needed."}`))
	if err != nil || !strings.Contains(out, "Proposal card") {
		t.Fatalf("retire = %q, %v", out, err)
	}
	if f, _ := s.Watchers(p.ID); len(f.Active()) != 1 {
		t.Fatal("retired without approval")
	}
}

func TestSystemPromptExplainsWatchers(t *testing.T) {
	s, p := setup(t)
	prompt := Runner{Store: s}.systemPrompt(p.ID)
	for _, want := range []string{"- watcher:", "Your watchers:", "needs no approval", "Monitors details", "proposal card", "RETIRE", "action=list", "FIRE", "python", "takes effect at once"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("system prompt lacks %q", want)
		}
	}
	found := false
	for _, tool := range ownerTools {
		if tool["function"].(map[string]any)["name"] == "watcher" {
			found = true
		}
	}
	if !found {
		t.Fatal("the watcher tool is not offered to the model")
	}
}

// FEN-445: the agent draws the watcher's icon; a drawing that breaks the
// rules is refused with why, and the watcher still starts (default glyph).
func TestWatcherToolTakesTheIconItDrew(t *testing.T) {
	s, p := setup(t)
	if _, err := s.CreateRequest(p.ID, "jordanlee", "Nightly build", "Fix it."); err != nil {
		t.Fatal(err)
	}
	seen := 0
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID, Seen: &seen}
	clock := `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/></svg>`
	args, _ := json.Marshal(clock)
	withIcon := strings.Replace(recheckArgs, `"what":`, `"icon":`+string(args)+`,"what":`, 1)
	out, err := tools.Call("watcher", json.RawMessage(withIcon))
	if err != nil || strings.Contains(out, "refused") {
		t.Fatalf("create = %q, %v", out, err)
	}
	c, _ := s.Main(p.ID)
	icon := c.Messages[len(c.Messages)-1].Proposal.Watcher.Icon
	if !strings.Contains(icon, `stroke-width="1.85"`) || !strings.Contains(icon, `<circle cx="12" cy="12" r="8.5"/>`) {
		t.Fatalf("icon %s", icon)
	}
	bad, _ := json.Marshal(`<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="8" fill="red"/></svg>`)
	other := strings.Replace(strings.Replace(recheckArgs, "nr-1-recheck", "nr-1-other", 1), `"what":`, `"icon":`+string(bad)+`,"what":`, 1)
	out, err = tools.Call("watcher", json.RawMessage(other))
	if err != nil || !strings.Contains(out, "Notice #") || !strings.Contains(out, "icon was refused") {
		t.Fatalf("create with a filled icon = %q, %v", out, err)
	}
	c, _ = s.Main(p.ID)
	if icon := c.Messages[len(c.Messages)-1].Proposal.Watcher.Icon; icon != "" {
		t.Fatalf("kept a refused icon: %s", icon)
	}
}
