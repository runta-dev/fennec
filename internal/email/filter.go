package email

import (
	"regexp"
	"strings"
)

// Filter decides which mail is worth the person's attention: mail written
// by a person to them, not newsletters, receipts, alerts or bounces.
type Filter struct {
	// Self are the mailbox's own addresses: mail from them is what Fennec
	// or the person sent.
	Self []string
	// Allow are addresses or @domains always let through (a customer whose
	// helpdesk sets bulk headers); Block are always dropped.
	Allow, Block []string
}

var automatedLocal = regexp.MustCompile(`^(.*no[-_.]?reply.*|.*do[-_.]?not[-_.]?reply.*|mailer-daemon|postmaster|notifications?|notify|alerts?|bounces?|bounce[-_.+].*|.*[-_.]bounces?|news(letter)?s?|marketing|promo(tions)?|digest|receipts?|calendar-notification|calendar-server|drive-shares-.*|comments-noreply|.*\+.*bounce.*)$`)

// bulkHeaders are set by mailing and marketing platforms.
var bulkHeaders = []string{
	"List-Unsubscribe", "X-Campaign", "X-Campaign-Id", "X-Mailchimp-Id", "X-MC-User",
	"X-Mailgun-Tag", "X-SG-EID", "X-Sendgrid-Eid", "X-Marketo-Id", "X-HubSpot-Id",
	"X-Mandrill-User", "X-Postmark-Tag", "X-Klaviyo-Id", "X-CSA-Complaints",
}

// Skip is why a message is dropped, or "" to keep it.
func (f Filter) Skip(m *Message) string {
	from := Address(m.From)
	if from == "" {
		return "no sender"
	}
	if matchAny(from, f.Block) {
		return "blocked sender"
	}
	for _, self := range f.Self {
		if strings.EqualFold(from, strings.TrimSpace(self)) {
			return "sent from this mailbox"
		}
	}
	if matchAny(from, f.Allow) {
		return ""
	}
	h := m.Header
	if v := strings.ToLower(strings.TrimSpace(h.Get("Auto-Submitted"))); v != "" && v != "no" {
		return "automatic message (" + v + ")"
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "bulk", "list", "junk", "auto_reply":
		return "bulk mail"
	}
	if h.Get("X-Autoreply") != "" || h.Get("X-Autorespond") != "" || strings.EqualFold(h.Get("X-Auto-Response-Suppress"), "All") && h.Get("Feedback-ID") != "" {
		return "automatic message"
	}
	if strings.TrimSpace(h.Get("Return-Path")) == "<>" {
		return "bounce"
	}
	if ct := strings.ToLower(h.Get("Content-Type")); strings.Contains(ct, "multipart/report") {
		return "delivery report"
	}
	senders := []string{from}
	if sender := addresses(h, "Sender"); len(sender) > 0 {
		senders = append(senders, Address(sender[0]))
	}
	for _, addr := range senders {
		local := addr
		if i := strings.LastIndex(addr, "@"); i >= 0 {
			local = addr[:i]
		}
		if automatedLocal.MatchString(local) {
			return "automated sender"
		}
	}
	if ct := strings.ToLower(h.Get("Content-Type")); strings.Contains(ct, "text/calendar") || h.Get("X-Google-Calendar-Content-Type") != "" {
		return "calendar invitation"
	}
	for _, p := range m.Parts {
		if p.MediaType == "text/calendar" || p.MediaType == "application/ics" {
			return "calendar invitation"
		}
	}
	// A Google Group (a shared support@ address) adds list headers to
	// every message a person writes to it: keep those.
	group := h.Get("X-Google-Group-Id") != "" || h.Get("Mailing-list") != "" && strings.Contains(strings.ToLower(h.Get("Mailing-list")), "googlegroups")
	if !group {
		for _, key := range bulkHeaders {
			if h.Get(key) != "" {
				return "marketing or newsletter"
			}
		}
		if h.Get("Feedback-ID") != "" || h.Get("X-SES-Outgoing") != "" && h.Get("List-Id") != "" {
			return "sent by a mailing service"
		}
	}
	return ""
}

func matchAny(addr string, list []string) bool {
	for _, item := range list {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if strings.HasPrefix(item, "@") {
			if strings.HasSuffix(addr, item) {
				return true
			}
			continue
		}
		if addr == item {
			return true
		}
	}
	return false
}
