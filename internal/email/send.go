package email

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/monitorutil"
)

// Outgoing is an email the person approved.
type Outgoing struct {
	// To and Cc are bare addresses; Gmail's reply must address exactly
	// these, or nothing is sent.
	To, Cc  []string
	Subject string
	Text    string
	// For a reply: the original's Message-ID header and Gmail thread ID.
	InReplyTo string
	Thread    string
}

// SendResult is what a send reports.
type SendResult struct {
	Status  string `json:"status"`
	Draft   string `json:"draft,omitempty"`
	Mailbox string `json:"mailbox,omitempty"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Link    string `json:"link,omitempty"`
}

// Draft target keys (monitorutil.OutboundDraft.Target).
const (
	TargetTo        = "to"
	TargetCc        = "cc"
	TargetSubject   = "subject"
	TargetInReplyTo = "in_reply_to"
	TargetThread    = "thread"
	TargetAccount   = "account"
	TargetMailbox   = "mailbox"
)

// NewDraft builds the outbound draft for an email: the fields the person
// sees and what the sender needs.
func NewDraft(project string, account int, mailbox string, o Outgoing) (monitorutil.OutboundDraft, error) {
	to, err := cleanAddresses(o.To)
	if err != nil {
		return monitorutil.OutboundDraft{}, err
	}
	cc, err := cleanAddresses(o.Cc)
	if err != nil {
		return monitorutil.OutboundDraft{}, err
	}
	if len(to) == 0 {
		return monitorutil.OutboundDraft{}, errors.New("email: no recipient")
	}
	subject := monitorutil.OneLine(o.Subject, 300)
	if subject == "" {
		return monitorutil.OutboundDraft{}, errors.New("email: no subject")
	}
	if o.InReplyTo != "" && !strings.HasPrefix(strings.TrimSpace(o.InReplyTo), "<") {
		return monitorutil.OutboundDraft{}, errors.New("email: in_reply_to is the original's Message-ID header, like <…@…>")
	}
	if o.Thread != "" && !hexID.MatchString(o.Thread) {
		return monitorutil.OutboundDraft{}, errors.New("email: thread is the Gmail thread_id from the event")
	}
	fields := []monitorutil.OutboundField{{Key: "From", Value: mailbox}, {Key: "To", Value: strings.Join(to, ", ")}}
	if len(cc) > 0 {
		fields = append(fields, monitorutil.OutboundField{Key: "Cc", Value: strings.Join(cc, ", ")})
	}
	fields = append(fields, monitorutil.OutboundField{Key: "Subject", Value: subject})
	target := map[string]string{
		TargetTo: strings.Join(to, ","), TargetCc: strings.Join(cc, ","), TargetSubject: subject,
		TargetInReplyTo: strings.TrimSpace(o.InReplyTo), TargetThread: o.Thread,
		TargetAccount: strconv.Itoa(account), TargetMailbox: mailbox,
	}
	return monitorutil.OutboundDraft{Project: project, Service: "email", Fields: fields, Target: target, Text: o.Text}, nil
}

// DraftFromFields builds an email draft from the outbound tool's fields.
func DraftFromFields(project string, f map[string]string, text string) (monitorutil.OutboundDraft, error) {
	mailbox := strings.ToLower(strings.TrimSpace(f["mailbox"]))
	if mailbox == "" {
		return monitorutil.OutboundDraft{}, errors.New("email: mailbox is required (the event's mailbox): it is the account the email is sent from")
	}
	account := 0
	if v := strings.TrimSpace(f["account"]); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 9 {
			return monitorutil.OutboundDraft{}, errors.New("email: account is the Google account index, 0-9")
		}
		account = n
	}
	for key := range f {
		switch key {
		case "to", "cc", "subject", "in_reply_to", "thread", "mailbox", "account":
		default:
			return monitorutil.OutboundDraft{}, fmt.Errorf("email: unknown field %q", key)
		}
	}
	return NewDraft(project, account, mailbox, Outgoing{
		To: []string{f["to"]}, Cc: []string{f["cc"]}, Subject: f["subject"], Text: text,
		InReplyTo: f["in_reply_to"], Thread: f["thread"],
	})
}

// SendDraft sends an approved draft for the outbound tool.
func SendDraft(ctx context.Context, home, project, draft string) (string, error) {
	res, err := SendApproved(ctx, home, project, draft, 0)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Email sent from %s to %s, subject %q: %s", res.Mailbox, res.To, res.Subject, res.Link), nil
}

func cleanAddresses(list []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range list {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			addrs := addresses(map[string][]string{"To": {part}}, "To")
			if len(addrs) != 1 {
				return nil, fmt.Errorf("email: %q is not an email address", part)
			}
			a := Address(addrs[0])
			if !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	return out, nil
}

// SendApproved sends a draft the person approved in the project channel,
// exactly as approved.
func SendApproved(ctx context.Context, home, project, draftID string, account int) (SendResult, error) {
	d, err := monitorutil.ClaimOutbound(board.Store{Home: home}, home, project, draftID)
	if err != nil {
		return SendResult{}, err
	}
	if d.Service != "email" {
		_ = monitorutil.FinishOutbound(home, d, "", errors.New("not an email draft"))
		return SendResult{}, fmt.Errorf("email: draft %s is for %s", d.ID, d.Service)
	}
	if n, err := strconv.Atoi(d.Target[TargetAccount]); err == nil {
		account = n
	}
	o := Outgoing{
		To: splitList(d.Target[TargetTo]), Cc: splitList(d.Target[TargetCc]), Subject: d.Target[TargetSubject],
		Text: d.Text, InReplyTo: d.Target[TargetInReplyTo], Thread: d.Target[TargetThread],
	}
	g := Gmail{Home: home, Account: account, Address: d.Target[TargetMailbox]}
	res, sendErr := g.Send(ctx, o)
	res.Draft = d.ID
	_ = monitorutil.FinishOutbound(home, d, res.Status+" "+res.Link, sendErr)
	return res, sendErr
}

// searchEscape encodes a Gmail search for the link fragment, like
// encodeURIComponent: Gmail reads a bare "+" as a space.
func searchEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ErrNotSent means the send stopped before Gmail sent anything.
var ErrNotSent = errors.New("email: not sent")

// Send sends o through Gmail's own compose or reply box, so it is threaded
// and saved in Sent like mail the person writes.
func (g Gmail) Send(ctx context.Context, o Outgoing) (SendResult, error) {
	res := SendResult{To: strings.Join(append(append([]string{}, o.To...), o.Cc...), ", "), Subject: o.Subject}
	if o.InReplyTo != "" {
		return g.reply(ctx, o, res)
	}
	return g.compose(ctx, o, res)
}

func (g Gmail) compose(ctx context.Context, o Outgoing, res SendResult) (SendResult, error) {
	q := url.Values{"view": {"cm"}, "fs": {"1"}, "tf": {"1"}, "to": {strings.Join(o.To, ",")}, "su": {o.Subject}}
	if len(o.Cc) > 0 {
		q.Set("cc", strings.Join(o.Cc, ","))
	}
	tab, err := openTab(ctx, g.Home, g.base()+"?"+q.Encode())
	if err != nil {
		return res, err
	}
	defer tab.Close()
	if !tab.WaitFor(ctx, `location.host !== 'mail.google.com' || !!document.querySelector('div[contenteditable=true][g_editable=true]')`, 60*time.Second) {
		return res, fmt.Errorf("%w: the compose box did not open", ErrNotSent)
	}
	if err := g.checkAccount(ctx, tab); err != nil {
		return res, err
	}
	if err := typeBody(ctx, tab, `document.querySelector('div[contenteditable=true][g_editable=true]')`, o.Text); err != nil {
		return res, err
	}
	if err := checkRecipients(ctx, tab, `document`, append(o.To, o.Cc...)); err != nil {
		return res, err
	}
	return g.clickSend(ctx, tab, `document`, res)
}

func (g Gmail) reply(ctx context.Context, o Outgoing, res SendResult) (SendResult, error) {
	tab, err := openTab(ctx, g.Home, g.base()+"#search/"+searchEscape("rfc822msgid:"+o.InReplyTo))
	if err != nil {
		return res, err
	}
	defer tab.Close()
	if err := g.checkAccount(ctx, tab); err != nil {
		return res, err
	}
	// Open the thread from the search result (Gmail no longer opens
	// threads from a hex ID in the link).
	row := `[...document.querySelectorAll('div[role=main] tr.zA')].find(tr => tr.offsetParent && (` + jsString(o.Thread) + ` === '' || !!tr.querySelector('[data-legacy-thread-id=' + JSON.stringify(` + jsString(o.Thread) + `) + ']')))`
	if !tab.WaitFor(ctx, `location.hash.startsWith('#search') && `+row, 60*time.Second) {
		return res, fmt.Errorf("%w: the original message was not found in this mailbox", ErrNotSent)
	}
	if err := tab.Eval(ctx, `(() => { const tr = `+row+`; for (const t of ['mousedown','mouseup','click']) tr.dispatchEvent(new MouseEvent(t, {bubbles: true, cancelable: true, view: window})); return true })()`, nil); err != nil {
		return res, err
	}
	if !tab.WaitFor(ctx, `document.querySelectorAll('div[role=main] [data-legacy-message-id]').length > 0 && !!document.querySelector('div[role=main] span.ams.bkH')`, 45*time.Second) {
		return res, fmt.Errorf("%w: the thread did not open", ErrNotSent)
	}
	var before []string
	_ = tab.Eval(ctx, `[...document.querySelectorAll('div[role=main] [data-legacy-message-id]')].map(e => e.getAttribute('data-legacy-message-id'))`, &before)
	clickReply := `(() => { const b = [...document.querySelectorAll('div[role=main] span.ams.bkH')].pop(); if (!b) return false; for (const t of ['mousedown','mouseup','click']) b.dispatchEvent(new MouseEvent(t, {bubbles: true, cancelable: true, view: window})); return true })()`
	var clicked bool
	if err := tab.Eval(ctx, clickReply, &clicked); err != nil || !clicked {
		return res, fmt.Errorf("%w: no Reply button", ErrNotSent)
	}
	box := `[...document.querySelectorAll('div[role=main] div[contenteditable=true][g_editable=true]')].pop()`
	if !tab.WaitFor(ctx, `!!`+box, 30*time.Second) {
		return res, fmt.Errorf("%w: the reply box did not open", ErrNotSent)
	}
	scope := `document.querySelector('div[role=main]')`
	if err := typeBody(ctx, tab, box, o.Text); err != nil {
		return res, err
	}
	if err := checkRecipients(ctx, tab, scope, append(o.To, o.Cc...)); err != nil {
		return res, err
	}
	known := map[string]bool{}
	for _, id := range before {
		known[id] = true
	}
	if err := pressSend(ctx, tab, scope); err != nil {
		return res, err
	}
	// The thread view shows no "Message sent" notice: the reply counts as
	// sent once it is in the thread and Gmail serves its original (which
	// it does only after the Undo window).
	var ik string
	_ = tab.Eval(ctx, `(window.GLOBALS && GLOBALS[9]) || ''`, &ik)
	deadline := time.Now().Add(75 * time.Second)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		var after []string
		_ = tab.Eval(ctx, `[...document.querySelectorAll('div[role=main] [data-legacy-message-id]')].map(e => e.getAttribute('data-legacy-message-id'))`, &after)
		for _, id := range after {
			if known[id] || !hexID.MatchString(id) {
				continue
			}
			res.Status, res.Mailbox, res.Link = "sent", g.Address, g.base()+"#sent"
			if ik != "" {
				raw, err := fetchRaw(ctx, tab, g.Account, ik, id)
				if err != nil {
					continue
				}
				if m, err := Parse(raw); err == nil && m.MessageID != "" {
					res.Link = g.MessageLink(m.MessageID)
				}
			}
			return res, nil
		}
		time.Sleep(1500 * time.Millisecond)
	}
	return res, errors.New("email: Gmail did not confirm the reply; check the thread before trying again")
}

func (g Gmail) checkAccount(ctx context.Context, tab gmailTab) error {
	if !tab.WaitFor(ctx, `location.host !== 'mail.google.com' || (window.GLOBALS && typeof GLOBALS[10] === 'string')`, 60*time.Second) {
		return fmt.Errorf("%w: Gmail did not load", ErrNotSent)
	}
	var who struct {
		Host    string `json:"host"`
		Address string `json:"address"`
	}
	_ = tab.Eval(ctx, `({host: location.host, address: (window.GLOBALS && GLOBALS[10]) || ''})`, &who)
	if who.Host != "mail.google.com" {
		return ErrSignedOut
	}
	if g.Address != "" && !strings.EqualFold(who.Address, g.Address) {
		return fmt.Errorf("%w: the cloud browser is signed in as %s, not %s", ErrNotSent, who.Address, g.Address)
	}
	return nil
}

// typeBody puts text at the top of the editor, line by line, as typing
// would (Gmail keeps the quoted original below it in a reply).
func typeBody(ctx context.Context, tab gmailTab, editor, text string) error {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n"), "\n")
	js := `(() => {
  const ed = ` + editor + `;
  if (!ed) return false;
  ed.focus();
  const sel = getSelection(); const r = document.createRange(); r.setStart(ed, 0); r.collapse(true); sel.removeAllRanges(); sel.addRange(r);
  const lines = ` + jsonLines(lines) + `;
  lines.forEach((line, i) => {
    if (i > 0) document.execCommand('insertLineBreak');
    if (line) document.execCommand('insertText', false, line);
  });
  document.execCommand('insertLineBreak');
  return ed.innerText.includes(lines.find(l => l.trim()) || '');
})()`
	var ok bool
	if err := tab.Eval(ctx, js, &ok); err != nil {
		return fmt.Errorf("%w: %v", ErrNotSent, err)
	}
	if !ok {
		return fmt.Errorf("%w: could not type the text", ErrNotSent)
	}
	return nil
}

func jsonLines(lines []string) string {
	parts := make([]string, len(lines))
	for i, l := range lines {
		parts[i] = jsString(l)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// checkRecipients compares the addresses Gmail filled in with the approved
// ones; any difference stops the send.
func checkRecipients(ctx context.Context, tab gmailTab, scope string, want []string) error {
	var got []string
	js := `(() => { const s = ` + scope + `; return [...new Set([...s.querySelectorAll('.afV[data-hovercard-id]')].map(e => e.getAttribute('data-hovercard-id').toLowerCase()))] })()`
	for i := 0; i < 10; i++ {
		if err := tab.Eval(ctx, js, &got); err == nil && len(got) > 0 {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	w := make([]string, 0, len(want))
	for _, a := range want {
		w = append(w, strings.ToLower(strings.TrimSpace(a)))
	}
	sort.Strings(w)
	sort.Strings(got)
	if strings.Join(w, ",") != strings.Join(got, ",") {
		return fmt.Errorf("%w: Gmail would send to %s, but %s was approved", ErrNotSent, orNone(got), strings.Join(w, ", "))
	}
	return nil
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "no one"
	}
	return strings.Join(list, ", ")
}

// clickSend presses Send and waits until Gmail reports the message sent
// and its Undo window has passed: closing the tab earlier could cancel it.
func pressSend(ctx context.Context, tab gmailTab, scope string) error {
	js := `(() => { const s = ` + scope + `; const b = [...s.querySelectorAll('div[role=button].aoO')].pop(); if (!b) return false; for (const t of ['mousedown','mouseup','click']) b.dispatchEvent(new MouseEvent(t, {bubbles: true, cancelable: true, view: window})); return true })()`
	var clicked bool
	if err := tab.Eval(ctx, js, &clicked); err != nil || !clicked {
		return fmt.Errorf("%w: no Send button", ErrNotSent)
	}
	return nil
}

func (g Gmail) clickSend(ctx context.Context, tab gmailTab, scope string, res SendResult) (SendResult, error) {
	if err := pressSend(ctx, tab, scope); err != nil {
		return res, err
	}
	if !tab.WaitFor(ctx, `!!document.querySelector('#link_vsm')`, 60*time.Second) {
		return res, errors.New("email: Gmail did not confirm the send; check Sent before trying again")
	}
	tab.WaitFor(ctx, `(() => { const u = document.querySelector('#link_undo'); return !u || !u.offsetParent || !u.innerText.trim() })()`, 40*time.Second)
	time.Sleep(2 * time.Second)
	res.Status = "sent"
	res.Mailbox = g.Address
	res.Link = g.base() + "#sent"
	return res, nil
}
