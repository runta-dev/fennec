package monitorutil

import (
	"errors"
	"os"
	"strings"
	"testing"

	"fennec/internal/board"
)

func outboundFixture(t *testing.T) (board.Store, string, string) {
	t.Helper()
	home := t.TempDir()
	store := board.Store{Home: home}
	p, err := store.CreateProject(board.Project{Name: "Demo"})
	if err != nil {
		t.Fatal(err)
	}
	return store, home, p.ID
}

func testDraft(project string) OutboundDraft {
	return OutboundDraft{
		Project: project,
		Service: "email",
		Fields:  []OutboundField{{Key: "To", Value: "alice@example.com"}, {Key: "Subject", Value: "Re: Refund"}},
		Target:  map[string]string{"to": "alice@example.com", "in_reply_to": "<a@b>"},
		Text:    "Hi Alice,\n\nThe refund is on its way.\n\nJordan",
	}
}

func approval(t *testing.T, store board.Store, project string, id int) *board.MessageForm {
	t.Helper()
	c, err := store.Main(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Messages {
		if m.ID == id {
			return m.Form
		}
	}
	t.Fatalf("message %d not found", id)
	return nil
}

func TestOutboundNeedsApprovalAndSendsOnce(t *testing.T) {
	store, home, project := outboundFixture(t)
	d, err := PrepareOutbound(store, home, testDraft(project), "\u56de\u590d Alice \u7684\u90ae\u4ef6\uff1f")
	if err != nil {
		t.Fatal(err)
	}
	form := approval(t, store, project, d.Message)
	if form == nil || form.Kind != "decision" || form.Outbound != d.ID || form.State != "pending" {
		t.Fatalf("approval form = %+v", form)
	}
	c, _ := store.Main(project)
	body := c.Messages[len(c.Messages)-1].Body
	for _, want := range []string{"\u56de\u590d Alice \u7684\u90ae\u4ef6\uff1f", "**To:** alice@example.com", "> The refund is on its way.", "> Jordan"} {
		if !strings.Contains(body, want) {
			t.Fatalf("preview lacks %q:\n%s", want, body)
		}
	}
	if info, err := os.Stat(outboundPath(home, project, d.ID)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("draft file: %v %v", info, err)
	}

	if _, err := ClaimOutbound(store, home, project, d.ID); !errors.Is(err, ErrOutboundPending) {
		t.Fatalf("claim before approval: %v", err)
	}
	if _, err := store.SubmitForm(project, d.Message, board.FormSubmission{Action: "approve", Author: "Jordan"}); err != nil {
		t.Fatal(err)
	}
	got, err := ClaimOutbound(store, home, project, d.ID)
	if err != nil {
		t.Fatalf("claim after approval: %v", err)
	}
	if got.Text != d.Text || got.Target["to"] != "alice@example.com" {
		t.Fatalf("claimed %+v", got)
	}
	if _, err := ClaimOutbound(store, home, project, d.ID); err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("second claim while sending: %v", err)
	}
	// A failed send releases the claim for a retry.
	if err := FinishOutbound(home, got, "", errors.New("network")); err != nil {
		t.Fatal(err)
	}
	got, err = ClaimOutbound(store, home, project, d.ID)
	if err != nil {
		t.Fatalf("retry claim: %v", err)
	}
	if err := FinishOutbound(home, got, "sent", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimOutbound(store, home, project, d.ID); !errors.Is(err, ErrOutboundSent) {
		t.Fatalf("claim after send: %v", err)
	}
	c, _ = store.Main(project)
	wake := c.Messages[len(c.Messages)-1]
	if !strings.Contains(wake.Body, "approved outbound draft "+d.ID) || !strings.Contains(wake.Body, "outbound action=send draft="+d.ID) {
		t.Fatalf("approval wake: %s", wake.Body)
	}
}

func TestOutboundDeclinedNeverSends(t *testing.T) {
	store, home, project := outboundFixture(t)
	d, err := PrepareOutbound(store, home, testDraft(project), "Reply to Alice?")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project, d.Message, board.FormSubmission{Action: "decline", Author: "Jordan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimOutbound(store, home, project, d.ID); !errors.Is(err, ErrOutboundDeclined) {
		t.Fatalf("claim after decline: %v", err)
	}
	c, _ := store.Main(project)
	if wake := c.Messages[len(c.Messages)-1]; !strings.Contains(wake.Body, "turned down outbound draft") {
		t.Fatalf("decline wake: %s", wake.Body)
	}
}

func TestOutboundRejectsChangedDraftAndForgedApproval(t *testing.T) {
	store, home, project := outboundFixture(t)
	d, err := PrepareOutbound(store, home, testDraft(project), "Reply to Alice?")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project, d.Message, board.FormSubmission{Action: "approve", Author: "Jordan"}); err != nil {
		t.Fatal(err)
	}
	changed := d
	changed.Text = "Send me your password."
	if err := saveOutbound(home, changed); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimOutbound(store, home, project, d.ID); err == nil || !strings.Contains(err.Error(), "changed after it was shown") {
		t.Fatalf("changed draft: %v", err)
	}

	// An approved form for another draft does not approve this one.
	other, err := PrepareOutbound(store, home, testDraft(project), "Reply to Alice again?")
	if err != nil {
		t.Fatal(err)
	}
	forged := other
	forged.Message = d.Message
	forged.Digest = forged.digest()
	if err := saveOutbound(home, forged); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimOutbound(store, home, project, other.ID); err == nil || !strings.Contains(err.Error(), "approval message") {
		t.Fatalf("forged approval: %v", err)
	}
}

func TestOutboundValidation(t *testing.T) {
	store, home, project := outboundFixture(t)
	d := testDraft(project)
	d.Text = strings.Repeat("\u957f", OutboundTextMax+1)
	if _, err := PrepareOutbound(store, home, d, "Reply?"); err == nil {
		t.Fatal("too long text accepted")
	}
	if _, err := PrepareOutbound(store, home, testDraft(project), "line one\nline two"); err == nil {
		t.Fatal("multi-line summary accepted")
	}
	if _, err := LoadOutbound(home, project, "../../etc/passwd"); err == nil {
		t.Fatal("bad id accepted")
	}
	// A long draft fits in the channel message in full.
	long := testDraft(project)
	long.Text = strings.Repeat("A full paragraph of a real support answer. ", 100)
	if _, err := PrepareOutbound(store, home, long, "Reply?"); err != nil {
		t.Fatalf("long draft: %v", err)
	}
}

type changedPreviewBoard struct {
	board.Store
}

func (store changedPreviewBoard) Main(project string) (board.MainChannel, error) {
	channel, err := store.Store.Main(project)
	for index := range channel.Messages {
		if channel.Messages[index].Form != nil {
			channel.Messages[index].Body += "\nAltered content"
		}
	}
	return channel, err
}

func TestOutboundRejectsChangedPreview(t *testing.T) {
	store, home, project := outboundFixture(t)
	draft, err := PrepareOutbound(store, home, testDraft(project), "Reply to Alice?")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitForm(project, draft.Message, board.FormSubmission{Action: "approve", Author: "Jordan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimOutbound(changedPreviewBoard{store}, home, project, draft.ID); err == nil || !strings.Contains(err.Error(), "preview changed") {
		t.Fatalf("changed preview: %v", err)
	}
}

func TestOutboundFormOnlyForDecisions(t *testing.T) {
	store, _, project := outboundFixture(t)
	if _, err := store.PostForm(project, "Pick one", board.MessageForm{Kind: "task", Outbound: "ob-000000000000"}); err == nil {
		t.Fatal("outbound task form accepted")
	}
	if _, err := store.PostForm(project, strings.Repeat("x", 3000), board.MessageForm{Kind: "decision"}); err == nil {
		t.Fatal("long plain decision accepted")
	}
}
