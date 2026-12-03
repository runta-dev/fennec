package preview

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLegacyReferencesBecomeTypedAttachments(t *testing.T) {
	ref := "pv_" + strings.Repeat("a", 32)
	for _, prefix := range []string{"fennec-preview://", "http://localhost:47823/p/", "http://127.0.0.1:47823/p/"} {
		text, refs := ExtractLegacy("Before [Chart](" + prefix + "amber-cedar/" + ref + ") after")
		if text != "Before  after" || len(refs) != 1 || refs[0] != (Reference{Session: "amber-cedar", Ref: ref, Title: "Chart"}) {
			t.Fatalf("%q: %q %+v", prefix, text, refs)
		}
		text, refs = ExtractLegacy(prefix + "amber-cedar/" + ref)
		if text != "" || len(refs) != 1 || !refs[0].Valid() {
			t.Fatalf("bare: %q %+v", text, refs)
		}
	}
}

func TestDecodeReplyReferences(t *testing.T) {
	ref := Reference{Session: "amber-cedar", Ref: "pv_" + strings.Repeat("a", 32), Title: "Chart"}
	data, _ := json.Marshal(map[string]any{"body": "Ready", "previews": []Reference{ref}})
	body, refs, err := DecodeReply(string(data))
	if err != nil || body != "Ready" || len(refs) != 1 || refs[0] != ref {
		t.Fatalf("%q %+v %v", body, refs, err)
	}
	for _, text := range []string{"Plain report", `{"body":"JSON example"}`} {
		body, refs, err := DecodeReply(text)
		if body != text || refs != nil || err != nil {
			t.Fatalf("ordinary text changed: %q", text)
		}
	}
	if _, _, err := DecodeReply(`{"body":"Ready","previews":[{"session":"../bad","ref":"pv_bad"}]}`); err == nil {
		t.Fatal("accepted invalid reference")
	}
}

func TestSessionLogTypedReferenceRendersAsCard(t *testing.T) {
	ref := Reference{Session: "amber-cedar", Ref: "pv_" + strings.Repeat("b", 32), Title: "File"}
	data, _ := json.Marshal(ref)
	parts := Parse("Before\n" + string(data) + "\nAfter")
	if len(parts) != 3 || parts[1].Ref != ref.Ref || parts[1].Session != ref.Session {
		t.Fatalf("%+v", parts)
	}
	parts = Parse("```json\n" + string(data) + "\n```")
	if len(parts) != 1 || parts[0].Ref != "" {
		t.Fatal("converted a code example", parts)
	}
}
