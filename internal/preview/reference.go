package preview

import (
	"encoding/json"
	"regexp"
	"strings"

	"fennec/internal/sessionid"
)

type Reference struct {
	Session string `json:"session"`
	Ref     string `json:"ref"`
	Title   string `json:"title,omitempty"`
	Name    string `json:"name,omitempty"`
	MIME    string `json:"mime,omitempty"`
	Size    int64  `json:"size,omitempty"`
}

var referenceID = regexp.MustCompile(`^pv_[a-f0-9]{32}$`)
var legacyInline = regexp.MustCompile(`!?\[([^\]\n]*)\]\((?:fennec-preview://|http://(?:localhost|127\.0\.0\.1):47823/p/)([a-z0-9-]{3,40})/(pv_[a-f0-9]{32})\)|(?:fennec-preview://|http://(?:localhost|127\.0\.0\.1):47823/p/)([a-z0-9-]{3,40})/(pv_[a-f0-9]{32})`)
var unsupportedLegacy = regexp.MustCompile(`!?\[([^\]\n]*)\]\(fennec-preview:[^\s)]*\)|fennec-preview:[^\s)<]*`)

func (r Reference) Valid() bool {
	return sessionid.Valid(r.Session) && referenceID.MatchString(r.Ref) && len(r.Title) <= 512 && !strings.ContainsAny(r.Title, "\x00\r\n") && r.Size >= 0
}

func ExtractLegacy(text string) (string, []Reference) {
	if !strings.Contains(text, "fennec-preview:") && !strings.Contains(text, "http://localhost:47823/p/") && !strings.Contains(text, "http://127.0.0.1:47823/p/") {
		return strings.TrimSpace(text), nil
	}
	var refs []Reference
	text = legacyInline.ReplaceAllStringFunc(text, func(value string) string {
		match := legacyInline.FindStringSubmatch(value)
		ref := Reference{Session: match[2], Ref: match[3], Title: match[1]}
		if ref.Ref == "" {
			ref.Session, ref.Ref = match[4], match[5]
		}
		refs = append(refs, ref)
		return ""
	})
	text = unsupportedLegacy.ReplaceAllStringFunc(text, func(value string) string {
		match := unsupportedLegacy.FindStringSubmatch(value)
		if match[1] != "" {
			return match[1]
		}
		return "Preview"
	})
	return strings.TrimSpace(text), refs
}

func DecodeReply(text string) (string, []Reference, error) {
	var input struct {
		Body     *string     `json:"body"`
		Previews []Reference `json:"previews"`
	}
	if json.Unmarshal([]byte(text), &input) != nil || input.Body == nil || input.Previews == nil {
		return text, nil, nil
	}
	if len(input.Previews) > 16 {
		return "", nil, ErrInvalid
	}
	for _, ref := range input.Previews {
		if !ref.Valid() {
			return "", nil, ErrInvalid
		}
	}
	return *input.Body, input.Previews, nil
}
