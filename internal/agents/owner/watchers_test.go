package owner

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"fennec/internal/board"
)

const recheckArgs = `{"action":"create","name":"nr-1-recheck","title":"Recheck NR-1 tomorrow","what":"Looks at NR-1 once more a day later",
	"watch":{"kind":"thread","ref":"NR-1"},"every":"1d","wake":{"on":"every","note":"check the nightly build"},"retire":{"wakes":1},
	"why":"The fix can only be judged after tonight's build.","expect":"once, tomorrow"}`

func TestWatcherToolProposesAndNeverStartsByItself(t *testing.T) {
	s, p := setup(t)
	if _, err := s.CreateRequest(p.ID, "shiqimei", "Nightly build", "Fix it."); err != nil {
		t.Fatal(err)
	}
	seen := 0
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID, Seen: &seen}
	out, err := tools.Call("watcher", json.RawMessage(recheckArgs))
	if err != nil || !strings.Contains(out, "Proposal card #") {
		t.Fatalf("create = %q, %v", out, err)
	}
	c, _ := s.Main(p.ID)
	m := c.Messages[len(c.Messages)-1]
	if !m.Agent || m.Proposal == nil || m.Proposal.State != board.ProposalPending || m.Body != "The fix can only be judged after tonight's build." ||
		m.Proposal.Watcher.Every.String() != "1d" || m.Proposal.Watcher.Wake.Note != "check the nightly build" {
		t.Fatalf("card %+v %+v", m, m.Proposal)
	}
	f, _ := s.Watchers(p.ID)
	if len(f.Active()) != 0 {
		t.Fatal("started before approval")
	}
	list, _ := tools.Call("watcher", json.RawMessage(`{"action":"list"}`))
	if !strings.Contains(list, "Waiting for the person") || !strings.Contains(list, "thread NR-1") {
		t.Fatal(list)
	}
	// Rejected: the same idea is refused, with the person's reason.
	s.DecideWatcher(p.ID, m.ID, board.DecideReject, "shiqimei", "I check builds myself")
	again := strings.Replace(recheckArgs, "nr-1-recheck", "nr-1-again", 1)
	if _, err := tools.Call("watcher", json.RawMessage(again)); err == nil || !strings.Contains(err.Error(), "I check builds myself") {
		t.Fatalf("a rejected idea proposed again: %v", err)
	}
	if _, err := tools.Call("watcher", json.RawMessage(`{"action":"reason","proposal":999,"text":"x"}`)); err == nil {
		t.Fatal("a reason for a card that does not exist")
	}
	out, err = tools.Call("watcher", json.RawMessage(fmt.Sprintf(`{"action":"reason","proposal":%d,"text":"Builds fail loudly anyway"}`, m.ID)))
	if err != nil || !strings.Contains(out, "Saved") {
		t.Fatalf("reason = %q, %v", out, err)
	}
	list, _ = tools.Call("watcher", json.RawMessage(`{"action":"list"}`))
	if !strings.Contains(list, "Builds fail loudly anyway") {
		t.Fatal(list)
	}
	if !strings.Contains(list, "Proposals the person rejected") || !strings.Contains(list, "Builds fail loudly") {
		t.Fatal(list)
	}
}

func TestWatcherToolRefusesOtherProjectsAndBadDeclarations(t *testing.T) {
	s, p := setup(t)
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	for _, args := range []string{
		strings.Replace(recheckArgs, `"ref":"NR-1"`, `"ref":"FEN-1"`, 1), // not this project's
		strings.Replace(recheckArgs, `"every":"1d"`, `"every":"1m"`, 1),
		strings.Replace(recheckArgs, `"why":"The fix can only be judged after tonight's build.",`, ``, 1),
	} {
		if out, err := tools.Call("watcher", json.RawMessage(args)); err == nil {
			t.Fatalf("accepted %s: %s", args, out)
		}
	}
}

func TestWatcherToolCreatesLowRiskDirectlyWhenAllowed(t *testing.T) {
	s, p := setup(t)
	s.CreateRequest(p.ID, "shiqimei", "Nightly build", "Fix it.")
	if err := s.SetWatcherSettings(p.ID, board.WatcherSettings{AutoLowRisk: true}); err != nil {
		t.Fatal(err)
	}
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	out, err := tools.Call("watcher", json.RawMessage(recheckArgs))
	if err != nil || !strings.Contains(out, "directly") {
		t.Fatalf("create = %q, %v", out, err)
	}
	f, _ := s.Watchers(p.ID)
	if len(f.Active()) != 1 || !f.Active()[0].Auto {
		t.Fatalf("%+v", f)
	}
	// Words change at once; what it does needs a card.
	out, err = tools.Call("watcher", json.RawMessage(`{"action":"update","name":"nr-1-recheck","title":"Recheck NR-1 after the build"}`))
	if err != nil || !strings.Contains(out, "no approval needed") {
		t.Fatalf("update words = %q, %v", out, err)
	}
	out, err = tools.Call("watcher", json.RawMessage(`{"action":"update","name":"nr-1-recheck","every":"12h","why":"Twice a day is safer."}`))
	if err != nil || !strings.Contains(out, "Proposal card") {
		t.Fatalf("update cadence = %q, %v", out, err)
	}
	f, _ = s.Watchers(p.ID)
	if w := f.Find("nr-1-recheck"); w.Title != "Recheck NR-1 after the build" || w.Every.String() != "1d" {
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
	for _, want := range []string{"- watcher:", "Your watchers:", "proposal card", "retire rule", "action=list"} {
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
// rules is refused with why, and the card still goes out (default glyph).
func TestWatcherToolTakesTheIconItDrew(t *testing.T) {
	s, p := setup(t)
	if _, err := s.CreateRequest(p.ID, "shiqimei", "Nightly build", "Fix it."); err != nil {
		t.Fatal(err)
	}
	seen := 0
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID, Seen: &seen}
	clock := `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/></svg>`
	args, _ := json.Marshal(clock)
	withIcon := strings.Replace(recheckArgs, `"what":`, `"icon":`+string(args)+`,"what":`, 1)
	out, err := tools.Call("watcher", json.RawMessage(withIcon))
	if err != nil || strings.Contains(out, "refused") {
		t.Fatalf("create = %q, %v", out, err)
	}
	c, _ := s.Main(p.ID)
	icon := c.Messages[len(c.Messages)-1].Proposal.Watcher.Icon
	if !strings.Contains(icon, `stroke-width="2.25"`) || !strings.Contains(icon, `<circle cx="12" cy="12" r="8.5"/>`) {
		t.Fatalf("icon %s", icon)
	}
	bad, _ := json.Marshal(`<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="8" fill="red"/></svg>`)
	other := strings.Replace(strings.Replace(recheckArgs, "nr-1-recheck", "nr-1-other", 1), `"what":`, `"icon":`+string(bad)+`,"what":`, 1)
	out, err = tools.Call("watcher", json.RawMessage(other))
	if err != nil || !strings.Contains(out, "Proposal card #") || !strings.Contains(out, "icon was refused") {
		t.Fatalf("create with a filled icon = %q, %v", out, err)
	}
	c, _ = s.Main(p.ID)
	if icon := c.Messages[len(c.Messages)-1].Proposal.Watcher.Icon; icon != "" {
		t.Fatalf("kept a refused icon: %s", icon)
	}
}
