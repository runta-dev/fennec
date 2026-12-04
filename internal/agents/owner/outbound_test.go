package owner

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"fennec/internal/board"
	"fennec/internal/monitorutil"
)

func TestOutboundToolDraftsThenSendsOnlyAfterApproval(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home}
	p, err := store.CreateProject(board.Project{Name: "Demo"})
	if err != nil {
		t.Fatal(err)
	}
	var sent []monitorutil.OutboundDraft
	reg := monitorutil.OutboundRegistry{Home: home, Board: store, Senders: map[string]monitorutil.OutboundSender{
		"test-mail": {
			Draft: func(project string, f map[string]string, text string) (monitorutil.OutboundDraft, error) {
				if f["to"] == "" {
					return monitorutil.OutboundDraft{}, errors.New("no to")
				}
				return monitorutil.OutboundDraft{Fields: []monitorutil.OutboundField{{Key: "To", Value: f["to"]}}, Target: f, Text: text}, nil
			},
			Send: func(ctx context.Context, home, project, id string) (string, error) {
				d, err := monitorutil.ClaimOutbound(store, home, project, id)
				if err != nil {
					return "", err
				}
				sent = append(sent, d)
				return "delivered", monitorutil.FinishOutbound(home, d, "delivered", nil)
			},
		},
	}}
	tools := Tools{Store: store, Project: p.ID, Outbound: &Outbound{Draft: reg.Draft, Send: reg.Send}}
	if _, err := (Tools{Store: store, Project: p.ID}).Call("outbound", json.RawMessage(`{"action":"send","draft":"ob-000000000000"}`)); err == nil {
		t.Fatal("outbound without a server sender")
	}

	if _, err := tools.Call("outbound", json.RawMessage(`{"action":"draft","service":"nope","summary":"x","text":"y"}`)); err == nil || !strings.Contains(err.Error(), "test-mail") {
		t.Fatalf("unknown service: %v", err)
	}
	out, err := tools.Call("outbound", json.RawMessage(`{"action":"draft","service":"test-mail","summary":"Reply to Alice?","text":"Fixed, thanks!","fields":{"to":"alice@example.com"}}`))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`draft (ob-[0-9a-f]{12}) to the channel as message #(\d+)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("draft result: %s", out)
	}
	id := m[1]
	send := json.RawMessage(`{"action":"send","draft":"` + id + `"}`)
	if _, err := tools.Call("outbound", send); !errors.Is(err, monitorutil.ErrOutboundPending) {
		t.Fatalf("send before approval: %v", err)
	}
	if len(sent) != 0 {
		t.Fatal("sent before approval")
	}
	c, _ := store.Main(p.ID)
	msg := c.Messages[len(c.Messages)-1]
	if msg.Form == nil || msg.Form.Outbound != id || !strings.Contains(msg.Body, "> Fixed, thanks!") {
		t.Fatalf("approval message: %+v", msg)
	}
	if _, err := store.SubmitForm(p.ID, msg.ID, board.FormSubmission{Action: "approve", Author: "Jordan"}); err != nil {
		t.Fatal(err)
	}
	out, err = tools.Call("outbound", send)
	if err != nil || !strings.Contains(out, "delivered") || len(sent) != 1 || sent[0].Text != "Fixed, thanks!" {
		t.Fatalf("send after approval: %q %v %+v", out, err, sent)
	}
	if _, err := tools.Call("outbound", send); !errors.Is(err, monitorutil.ErrOutboundSent) || len(sent) != 1 {
		t.Fatalf("second send: %v (sent %d)", err, len(sent))
	}
}
