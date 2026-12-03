// Package email is the email monitor (FEN-715): it reads new mail from a
// mailbox signed in to the shared cloud browser (Gmail and Google
// Workspace, including shared support@ addresses delivered there), drops
// marketing and automatic notifications, and hands each real message, with
// its attachments, to Fennec as a Monitor event. Replies go out only after
// the person approved the exact text in the project channel
// (monitorutil.PrepareOutbound).
package email

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"golang.org/x/text/encoding/htmlindex"
)

// Message is a parsed email.
type Message struct {
	Header     mail.Header
	From       *mail.Address
	ReplyTo    []*mail.Address
	To, Cc     []*mail.Address
	Subject    string
	Date       time.Time
	MessageID  string
	InReplyTo  string
	References []string
	// Text is the body as plain text (from text/plain, else from HTML).
	Text string
	// Links are the http(s) links in the body, in order, without repeats.
	Links []string
	Parts []Part
}

// Part is an attached file (or an inline image, such as a pasted
// screenshot).
type Part struct {
	Name      string
	MediaType string
	Inline    bool
	Data      []byte
}

const (
	maxParts  = 40
	maxDepth  = 8
	maxHeader = 64 << 10
)

var wordDecoder = &mime.WordDecoder{CharsetReader: charsetReader}

func charsetReader(charset string, r io.Reader) (io.Reader, error) {
	enc, err := htmlindex.Get(strings.ToLower(strings.TrimSpace(charset)))
	if err != nil {
		return nil, fmt.Errorf("charset %q: %w", charset, err)
	}
	return enc.NewDecoder().Reader(r), nil
}

func decodeHeader(s string) string {
	if out, err := wordDecoder.DecodeHeader(s); err == nil {
		return strings.TrimSpace(out)
	}
	return strings.TrimSpace(s)
}

func addresses(h mail.Header, key string) []*mail.Address {
	raw := h.Get(key)
	if raw == "" {
		return nil
	}
	parser := mail.AddressParser{WordDecoder: wordDecoder}
	list, err := parser.ParseList(raw)
	if err != nil {
		a, err := parser.Parse(raw)
		if err != nil {
			return nil
		}
		list = []*mail.Address{a}
	}
	// Many mailers put encoded words inside a quoted name, which RFC 2047
	// does not allow but every mail client decodes.
	for _, a := range list {
		if strings.Contains(a.Name, "=?") {
			a.Name = decodeHeader(a.Name)
		}
	}
	return list
}

// Parse reads a raw RFC 5322 message.
func Parse(raw []byte) (*Message, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("email: %w", err)
	}
	m := &Message{Header: msg.Header}
	if from := addresses(msg.Header, "From"); len(from) > 0 {
		m.From = from[0]
	}
	m.ReplyTo = addresses(msg.Header, "Reply-To")
	m.To = addresses(msg.Header, "To")
	m.Cc = addresses(msg.Header, "Cc")
	m.Subject = decodeHeader(msg.Header.Get("Subject"))
	if d, err := msg.Header.Date(); err == nil {
		m.Date = d
	}
	m.MessageID = strings.TrimSpace(msg.Header.Get("Message-ID"))
	m.InReplyTo = strings.TrimSpace(msg.Header.Get("In-Reply-To"))
	m.References = strings.Fields(msg.Header.Get("References"))

	var plain, htmlBody []string
	walk(textproto(msg.Header), msg.Body, 0, &plain, &htmlBody, m)
	switch {
	case len(plain) > 0:
		m.Text = strings.Join(plain, "\n\n")
	case len(htmlBody) > 0:
		m.Text = HTMLToText(strings.Join(htmlBody, "\n"))
	}
	m.Text = normalizeText(m.Text)
	m.Links = links(m.Text, strings.Join(htmlBody, "\n"))
	return m, nil
}

type partHeader interface {
	Get(string) string
}

func textproto(h mail.Header) partHeader { return h }

func walk(h partHeader, body io.Reader, depth int, plain, htmlBody *[]string, m *Message) {
	if depth > maxDepth {
		return
	}
	mediaType, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		mediaType, params = "text/plain", map[string]string{"charset": "us-ascii"}
	}
	mediaType = strings.ToLower(mediaType)
	if strings.HasPrefix(mediaType, "multipart/") {
		if params["boundary"] == "" {
			return
		}
		r := multipart.NewReader(body, params["boundary"])
		for i := 0; i < maxParts*2; i++ {
			p, err := r.NextRawPart()
			if err != nil {
				return
			}
			walk(p.Header, p, depth+1, plain, htmlBody, m)
		}
		return
	}
	data, err := io.ReadAll(io.LimitReader(transferDecode(h.Get("Content-Transfer-Encoding"), body), 64<<20))
	if err != nil && len(data) == 0 {
		return
	}
	disposition, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	disposition = strings.ToLower(disposition)
	name := decodeHeader(dparams["filename"])
	if name == "" {
		name = decodeHeader(params["name"])
	}
	isText := mediaType == "text/plain" || mediaType == "text/html"
	if isText && disposition != "attachment" && name == "" {
		text := decodeCharset(data, params["charset"])
		if mediaType == "text/plain" {
			*plain = append(*plain, text)
		} else {
			*htmlBody = append(*htmlBody, text)
		}
		return
	}
	if mediaType == "message/rfc822" && name == "" {
		name = "message.eml"
	}
	if len(m.Parts) >= maxParts {
		return
	}
	if name == "" {
		name = "attachment" + extensionFor(mediaType)
	}
	m.Parts = append(m.Parts, Part{
		Name:      name,
		MediaType: mediaType,
		Inline:    disposition == "inline" || disposition == "" && h.Get("Content-ID") != "",
		Data:      data,
	})
}

func transferDecode(encoding string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &base64Cleaner{r: r})
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	}
	return r
}

// base64Cleaner drops the line breaks and spaces mail puts in base64.
type base64Cleaner struct{ r io.Reader }

func (c *base64Cleaner) Read(p []byte) (int, error) {
	for {
		n, err := c.r.Read(p)
		j := 0
		for _, b := range p[:n] {
			if b == '\r' || b == '\n' || b == ' ' || b == '\t' {
				continue
			}
			p[j] = b
			j++
		}
		if j > 0 || err != nil {
			return j, err
		}
	}
}

func decodeCharset(data []byte, charset string) string {
	charset = strings.ToLower(strings.TrimSpace(charset))
	if charset == "" || charset == "us-ascii" || charset == "utf-8" || charset == "utf8" {
		return strings.ToValidUTF8(string(data), "�")
	}
	r, err := charsetReader(charset, bytes.NewReader(data))
	if err != nil {
		return strings.ToValidUTF8(string(data), "�")
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return strings.ToValidUTF8(string(data), "�")
	}
	return string(out)
}

func extensionFor(mediaType string) string {
	switch mediaType {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "application/pdf":
		return ".pdf"
	case "text/calendar":
		return ".ics"
	}
	if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
		return exts[0]
	}
	return ""
}

var (
	reDropBlocks = regexp.MustCompile(`(?is)<(style|script|head|title)\b[^>]*>.*?</(style|script|head|title)\s*>`)
	reComments   = regexp.MustCompile(`(?s)<!--.*?-->`)
	reBreaks     = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/li|/tr|/h[1-6]|/blockquote|/table)\b[^>]*>`)
	reItems      = regexp.MustCompile(`(?i)<\s*li\b[^>]*>`)
	reAnchors    = regexp.MustCompile(`(?is)<a\b[^>]*\bhref\s*=\s*["']([^"']+)["'][^>]*>(.*?)</a\s*>`)
	reTags       = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpaces     = regexp.MustCompile(`[ \t\f\v\x{00a0}]+`)
	reBlank      = regexp.MustCompile(`\n{3,}`)
	reURL        = regexp.MustCompile(`https?://[^\s<>"'\x{3000}-\x{303f}\x{ff08}\x{ff09}]+`)
)

// HTMLToText turns an HTML mail body into readable text, keeping link
// targets next to their words.
func HTMLToText(s string) string {
	s = reComments.ReplaceAllString(s, "")
	s = reDropBlocks.ReplaceAllString(s, "")
	s = reAnchors.ReplaceAllStringFunc(s, func(a string) string {
		sub := reAnchors.FindStringSubmatch(a)
		href := html.UnescapeString(strings.TrimSpace(sub[1]))
		label := strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(sub[2], "")))
		if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") {
			return label
		}
		if label == "" || label == href {
			return href
		}
		return label + " (" + href + ")"
	})
	s = reItems.ReplaceAllString(s, "\n- ")
	s = reBreaks.ReplaceAllString(s, "\n")
	s = reTags.ReplaceAllString(s, "")
	return html.UnescapeString(s)
}

func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(reSpaces.ReplaceAllString(l, " "), " ")
	}
	s = strings.Join(lines, "\n")
	return strings.TrimSpace(reBlank.ReplaceAllString(s, "\n\n"))
}

var reHref = regexp.MustCompile(`(?i)\bhref\s*=\s*["'](https?://[^"']+)["']`)

func links(text, htmlBody string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		u = strings.TrimRight(html.UnescapeString(u), ".,;:!?)]}")
		if u == "" || seen[u] || len(out) >= 30 {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	for _, u := range reURL.FindAllString(text, -1) {
		add(u)
	}
	for _, sub := range reHref.FindAllStringSubmatch(htmlBody, -1) {
		add(sub[1])
	}
	return out
}

var reQuoteIntro = regexp.MustCompile(`(?m)^(On .{4,200} wrote:|\x{5728} ?.{2,200}\x{5199}\x{9053}[:\x{ff1a}]|-{2,} ?(Original Message|Forwarded message|\x{539f}\x{59cb}\x{90ae}\x{4ef6}) ?-{2,}|From: .+\nSent: .+)\s*$`)

// SplitQuoted separates the new text of a reply from the quoted history
// below it.
func SplitQuoted(text string) (fresh, quoted string) {
	if loc := reQuoteIntro.FindStringIndex(text); loc != nil && loc[0] > 0 {
		return strings.TrimSpace(text[:loc[0]]), strings.TrimSpace(text[loc[0]:])
	}
	lines := strings.Split(text, "\n")
	end := len(lines)
	for end > 0 && (strings.HasPrefix(lines[end-1], ">") || strings.TrimSpace(lines[end-1]) == "") {
		end--
	}
	if end > 0 && end < len(lines) {
		return strings.TrimSpace(strings.Join(lines[:end], "\n")), strings.TrimSpace(strings.Join(lines[end:], "\n"))
	}
	return text, ""
}

// Address is the bare lowercase address of a, or "".
func Address(a *mail.Address) string {
	if a == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(a.Address))
}

// Display is "Name <address>" or the address.
func Display(a *mail.Address) string {
	if a == nil {
		return ""
	}
	if strings.TrimSpace(a.Name) == "" {
		return a.Address
	}
	return strings.TrimSpace(a.Name) + " <" + a.Address + ">"
}

func displayList(list []*mail.Address) string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, Display(a))
	}
	return strings.Join(out, ", ")
}

var errEmpty = errors.New("email: empty message")
