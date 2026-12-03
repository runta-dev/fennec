package email

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"fennec/internal/monitorutil"
)

// Gmail reads a Gmail or Google Workspace mailbox through the shared cloud
// browser's signed-in session (FEN-647 keeps it alive). No OAuth client or
// app password is needed: the person signs in to Google once in a channel
// login screen. A support@ group or a delegated mailbox works the same way
// when its mail reaches this inbox.
type Gmail struct {
	Home string
	// Account is the /u/N index of the signed-in account.
	Account int
	// Address, when set, must match the signed-in account: a different
	// account is reported instead of read.
	Address string
	Filter  Filter
}

// ErrSignedOut means the browser is not signed in to Google.
var ErrSignedOut = errors.New("gmail: not signed in to Google in the cloud browser")

// gmailTab is what the monitor needs from a browser tab (a fake in tests).
type gmailTab interface {
	Navigate(ctx context.Context, url string) error
	Eval(ctx context.Context, expr string, out any) error
	WaitFor(ctx context.Context, expr string, timeout time.Duration) bool
	InsertText(ctx context.Context, text string) error
	Call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error)
	Screenshot(ctx context.Context, path string) error
	Close()
}

var openTab = func(ctx context.Context, home, url string) (gmailTab, error) {
	return monitorutil.OpenSharedTab(ctx, home, url)
}

func (g Gmail) base() string {
	return fmt.Sprintf("https://mail.google.com/mail/u/%d/", g.Account)
}

// MessageLink opens a message in Gmail web by its Message-ID header
// (Gmail no longer opens a thread from a hex ID in the link).
func (g Gmail) MessageLink(messageID string) string {
	if strings.TrimSpace(messageID) == "" {
		return g.base() + "#inbox"
	}
	return g.base() + "#search/" + searchEscape("rfc822msgid:"+strings.TrimSpace(messageID))
}

// inboxRow is one thread in the inbox list.
type inboxRow struct {
	Thread string `json:"thread"`
	Last   string `json:"last"`
	Unread bool   `json:"unread"`
}

type session struct {
	Signed  bool       `json:"signed"`
	Address string     `json:"address"`
	IK      string     `json:"ik"`
	Rows    []inboxRow `json:"rows"`
	Ready   bool       `json:"ready"`
}

const readSessionJS = `(() => {
  const signed = location.host === 'mail.google.com';
  const g = window.GLOBALS || [];
  let address = typeof g[10] === 'string' ? g[10] : '';
  if (!address) {
    const a = document.querySelector('a[aria-label*="@"][href*="accounts.google.com"]');
    const m = a && /([^\s()]+@[^\s()]+)/.exec(a.getAttribute('aria-label') || '');
    address = m ? m[1] : '';
  }
  const rows = [...document.querySelectorAll('tr.zA')].slice(0, 60).map(tr => {
    const s = tr.querySelector('[data-legacy-thread-id]');
    return s ? {thread: s.getAttribute('data-legacy-thread-id') || '', last: s.getAttribute('data-legacy-last-message-id') || '', unread: tr.classList.contains('zE')} : null;
  }).filter(Boolean);
  const ready = rows.length > 0 || !!document.querySelector('div[role=main] td.TC');
  return {signed, address, ik: typeof g[9] === 'string' ? g[9] : '', rows, ready};
})()`

func (g Gmail) openInbox(ctx context.Context) (gmailTab, session, error) {
	tab, err := openTab(ctx, g.Home, g.base()+"#inbox")
	if err != nil {
		return nil, session{}, err
	}
	var s session
	ok := tab.WaitFor(ctx, `location.host === 'accounts.google.com' || location.host === 'workspace.google.com' || location.host === 'www.google.com' || document.querySelectorAll('tr.zA').length > 0 || !!document.querySelector('div[role=main] td.TC')`, 45*time.Second)
	if err := tab.Eval(ctx, readSessionJS, &s); err != nil {
		tab.Close()
		return nil, s, err
	}
	if !s.Signed && ok {
		tab.Close()
		return nil, s, ErrSignedOut
	}
	if !ok || !s.Ready || s.IK == "" {
		tab.Close()
		return nil, s, errors.New("gmail: the inbox did not load")
	}
	if g.Address != "" && s.Address != "" && !strings.EqualFold(g.Address, s.Address) {
		tab.Close()
		return nil, s, fmt.Errorf("gmail: the cloud browser is signed in as %s, not %s", s.Address, g.Address)
	}
	return tab, s, nil
}

var hexID = regexp.MustCompile(`^[0-9a-f]{8,20}$`)

// rawJS downloads one message's original (RFC 5322) as base64.
func rawJS(account int, ik, id string) string {
	u := fmt.Sprintf("/mail/u/%d/?ik=%s&view=att&th=%s&attid=0&disp=comp&safe=1&zw", account, ik, id)
	return `(async () => {
  const r = await fetch(` + jsString(u) + `, {credentials: 'include'});
  if (!r.ok) return {status: r.status};
  const buf = new Uint8Array(await r.arrayBuffer());
  if (buf.length > 40 * 1024 * 1024) return {status: 413};
  let bin = '';
  for (let i = 0; i < buf.length; i += 0x8000) bin += String.fromCharCode.apply(null, buf.subarray(i, i + 0x8000));
  return {status: r.status, data: btoa(bin)};
})()`
}

func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func fetchRaw(ctx context.Context, tab gmailTab, account int, ik, id string) ([]byte, error) {
	if !hexID.MatchString(id) {
		return nil, fmt.Errorf("gmail: bad message id %q", id)
	}
	var res struct {
		Status int    `json:"status"`
		Data   string `json:"data"`
	}
	if err := tab.Eval(ctx, rawJS(account, ik, id), &res); err != nil {
		return nil, err
	}
	if res.Status != 200 {
		return nil, fmt.Errorf("gmail: original message: HTTP %d", res.Status)
	}
	raw, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || !strings.Contains(string(raw[:min(len(raw), maxHeader)]), ":") {
		return nil, errEmpty
	}
	return raw, nil
}

// pollState remembers which messages were already handled.
type pollState struct {
	Address string               `json:"address,omitempty"`
	Started time.Time            `json:"started"`
	Seen    map[string]time.Time `json:"seen"`
}

func loadState(path string) pollState {
	var st pollState
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	if st.Seen == nil {
		st.Seen = map[string]time.Time{}
	}
	return st
}

func saveState(path string, st pollState) error {
	if len(st.Seen) > 3000 {
		type kv struct {
			k string
			t time.Time
		}
		list := make([]kv, 0, len(st.Seen))
		for k, t := range st.Seen {
			list = append(list, kv{k, t})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].t.After(list[j].t) })
		st.Seen = map[string]time.Time{}
		for _, e := range list[:2000] {
			st.Seen[e.k] = e.t
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Verdict is one inbox thread in a dry run.
type Verdict struct {
	From    string `json:"from"`
	Subject string `json:"subject"`
	Skip    string `json:"skip,omitempty"`
}

// DryRun classifies the newest inbox threads without recording or sending
// anything: what the monitor would forward and what it would filter.
func (g Gmail) DryRun(ctx context.Context, limit int) ([]Verdict, error) {
	tab, s, err := g.openInbox(ctx)
	if err != nil {
		return nil, err
	}
	defer tab.Close()
	filter := g.Filter
	filter.Self = append(filter.Self, s.Address, g.Address)
	var out []Verdict
	for i, r := range s.Rows {
		if i >= limit {
			break
		}
		raw, err := fetchRaw(ctx, tab, g.Account, s.IK, r.Last)
		if err != nil {
			out = append(out, Verdict{Skip: "unreadable: " + err.Error()})
			continue
		}
		m, err := Parse(raw)
		if err != nil {
			out = append(out, Verdict{Skip: "unreadable"})
			continue
		}
		out = append(out, Verdict{From: Address(m.From), Subject: monitorutil.OneLine(m.Subject, 60), Skip: filter.Skip(m)})
	}
	return out, nil
}

// PollResult summarizes one check.
type PollResult struct {
	Address  string
	Baseline bool
	Checked  int
	Emitted  int
	Skipped  map[string]int
}

// Poll checks the inbox once and writes one event line to out for each new
// message a person wrote. The first run records what is there and sends
// nothing, so old mail never floods the channel.
func (g Gmail) Poll(ctx context.Context, statePath, attachDir string, out io.Writer) (PollResult, error) {
	res := PollResult{Skipped: map[string]int{}}
	tab, s, err := g.openInbox(ctx)
	if err != nil {
		return res, err
	}
	defer tab.Close()
	res.Address = s.Address
	st := loadState(statePath)
	now := time.Now().UTC()
	if st.Started.IsZero() || (st.Address != "" && s.Address != "" && !strings.EqualFold(st.Address, s.Address)) {
		st = pollState{Address: s.Address, Started: now, Seen: map[string]time.Time{}}
		for _, r := range s.Rows {
			st.Seen[r.Last] = now
		}
		res.Baseline = true
		res.Checked = len(s.Rows)
		return res, saveState(statePath, st)
	}
	if st.Address == "" {
		st.Address = s.Address
	}
	filter := g.Filter
	if s.Address != "" {
		filter.Self = append(filter.Self, s.Address)
	}
	if g.Address != "" {
		filter.Self = append(filter.Self, g.Address)
	}
	mailbox := s.Address
	if mailbox == "" {
		mailbox = g.Address
	}
	// Oldest first, so the channel reads in order.
	for i := len(s.Rows) - 1; i >= 0; i-- {
		r := s.Rows[i]
		if r.Last == "" || !hexID.MatchString(r.Last) {
			continue
		}
		res.Checked++
		if _, seen := st.Seen[r.Last]; seen {
			continue
		}
		raw, err := fetchRaw(ctx, tab, g.Account, s.IK, r.Last)
		if err != nil {
			log.Printf("email: %s: %v", r.Last, err)
			continue // retried next time
		}
		st.Seen[r.Last] = now
		m, err := Parse(raw)
		if err != nil {
			res.Skipped["unreadable"]++
			continue
		}
		if !m.Date.IsZero() && m.Date.Before(st.Started.Add(-24*time.Hour)) {
			// An old thread moved back into the inbox without new mail.
			res.Skipped["old"]++
			continue
		}
		if why := filter.Skip(m); why != "" {
			res.Skipped[why]++
			continue
		}
		thread := r.Thread
		if thread == "" {
			thread = r.Last
		}
		ev := BuildEvent(m, EventData{Mailbox: mailbox, GmailID: r.Last, ThreadID: thread, Link: g.MessageLink(m.MessageID)}, attachDir)
		if err := monitorutil.EmitEvent(out, ev); err != nil {
			return res, err
		}
		res.Emitted++
	}
	return res, saveState(statePath, st)
}
