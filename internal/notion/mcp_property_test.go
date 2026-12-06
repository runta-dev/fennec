package notion

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

func randomNotionID(r *rand.Rand) string {
	const hex = "0123456789abcdef"
	var b strings.Builder
	for range 32 {
		b.WriteByte(hex[r.Intn(len(hex))])
	}
	return b.String()
}

func xmlAttr(t *testing.T, value string) string {
	var b bytes.Buffer
	if err := xml.EscapeText(&b, []byte(value)); err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(b.String(), `"`, "&quot;")
}

// Hosted MCP's XML discussions yield every comment of each unresolved
// discussion, in order, with its discussion, author and text, and nothing
// from resolved ones.
func TestPropertyHostedDiscussionsYieldUnresolvedComments(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		pageID := NormalizeID(randomNotionID(r))
		var doc strings.Builder
		var want []Comment
		discussions := r.Intn(4)
		fmt.Fprintf(&doc, `<discussions total-count="%d">`, discussions)
		for d := range discussions {
			discID := fmt.Sprintf("discussion://p/%s/d%d", proptest.Word(r, 6), d)
			resolved := r.Intn(3) == 0
			fmt.Fprintf(&doc, `<discussion id="%s" resolved="%v">`, xmlAttr(t, discID), resolved)
			for c := range 1 + r.Intn(3) {
				id := fmt.Sprintf("c%d-%d", d, c)
				userID, name := "u-"+proptest.Word(r, 6), proptest.Pick(r, "", proptest.Word(r, 8)+"@example.com", proptest.Multibyte(r))
				user := "user://" + userID
				if name != "" {
					user += "/" + name
				}
				text := proptest.Pick(r, proptest.Printable(r, 40), proptest.Multibyte(r)+" <ok> & done", "  "+proptest.Word(r, 10)+"\n")
				at := fmt.Sprintf("2026-12-0%dT07:%02d:09.057Z", 1+r.Intn(9), r.Intn(60))
				fmt.Fprintf(&doc, `<comment id="%s" url="https://app.notion.com/p/%s?d=d%d" user-url="%s" datetime="%s" by-you="false">%s</comment>`, id, strings.ReplaceAll(pageID, "-", ""), d, xmlAttr(t, user), at, xmlAttr(t, text))
				if !resolved && strings.TrimSpace(text) != "" {
					want = append(want, Comment{ID: id, DiscussionID: discID, AuthorID: userID, AuthorName: name, Text: strings.TrimSpace(text), CreatedTime: at})
				}
			}
			doc.WriteString(`</discussion>`)
		}
		doc.WriteString(`</discussions>`)
		payload, err := json.Marshal(map[string]string{"suggested_edits_status": "included", "text": doc.String()})
		if err != nil {
			t.Fatal(err)
		}
		got := parseMCPComments(pageID, string(payload))
		if len(got) != len(want) {
			t.Fatalf("got %d comments, want %d from %s", len(got), len(want), doc.String())
		}
		for i, c := range got {
			w := want[i]
			if c.ID != w.ID || c.DiscussionID != w.DiscussionID || c.AuthorID != w.AuthorID || c.AuthorName != w.AuthorName || c.Text != w.Text || c.CreatedTime != w.CreatedTime || c.PageID != pageID {
				t.Fatalf("comment %d = %+v, want %+v", i, c, w)
			}
		}
	})
}

// A comment posted through notion-create-comment always names its page, and
// its discussion too when it replies in one, with the trimmed text.
func TestPropertyHostedCommentsAlwaysNameTheirPage(t *testing.T) {
	var calls []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var req struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": "2025-03-26"}})
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"tools": []map[string]string{{"name": "notion-create-comment"}}}})
		case "tools/call":
			args, _ := req.Params["arguments"].(map[string]any)
			calls = append(calls, args)
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"content": []map[string]string{{"type": "text", "text": `{"result":{"id":"cmt-1","discussion_id":"disc-1"}}`}}}})
		}
	}))
	defer srv.Close()
	client, err := NewMCPClient(Config{AuthMode: AuthModeMCPOAuth, AccessToken: "tok-test", MCPURL: srv.URL}, filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		calls = nil
		raw := randomNotionID(r)
		page := proptest.Pick(r, raw, NormalizeID(raw), "https://app.notion.com/p/Spec-"+raw)
		discussion := proptest.Pick(r, "", "discussion://p/b/"+proptest.Word(r, 8), " d"+proptest.Word(r, 6)+" ")
		text := proptest.Pick(r, " ", "") + proptest.Printable(r, 30) + "x"
		if _, err := client.CreateComment(context.Background(), page, discussion, text); err != nil {
			t.Fatal(err)
		}
		if len(calls) != 1 {
			t.Fatalf("%d tool calls", len(calls))
		}
		args := calls[0]
		if args["page_id"] != NormalizeID(raw) {
			t.Fatalf("page %q discussion %q: page_id %v", page, discussion, args["page_id"])
		}
		if d := strings.TrimSpace(discussion); d != "" && args["discussion_id"] != d || d == "" && args["discussion_id"] != nil {
			t.Fatalf("discussion %q: discussion_id %v", discussion, args["discussion_id"])
		}
		data, _ := json.Marshal(args["rich_text"])
		want, _ := json.Marshal([]map[string]any{{"type": "text", "text": map[string]string{"content": strings.TrimSpace(text)}}})
		if !bytes.Equal(data, want) {
			t.Fatalf("rich_text %s, want %s", data, want)
		}
	})
}
