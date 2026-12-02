package board

import (
	"strings"
	"testing"
)

func TestPublicReportText(t *testing.T) {
	const workspace = "/root/.fen/ebfaf8e5f4a674c90e44b5c79cb14fa6/"
	const preview = "[fox.md](http://localhost:47823/p/ebfaf8e5f4a674c90e44b5c79cb14fa6/pv_123)"
	for _, test := range []struct{ name, input, want string }{
		{"inline", "Wrote `" + workspace + "fox.md`.", "Wrote `fox.md`."},
		{"relative directory", workspace + "reports/fox.md", "reports/fox.md"},
		{"local link", "[fox.md](" + workspace + "fox.md)", "fox.md"},
		{"file link", "[fox.md](file://" + workspace + "fox.md)", "fox.md"},
		{"preview", preview, preview},
		{"other paths", "src/app.rs /Users/person/project/fox.md /root/.fen/board/config.json", "src/app.rs /Users/person/project/fox.md /root/.fen/board/config.json"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := publicReportText(test.input); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestReviewPathsAreRewrittenBeforeAnchors(t *testing.T) {
	const path = "/root/.fen/ebfaf8e5f4a674c90e44b5c79cb14fa6/fox.md"
	reply := MainReply{Text: "Read " + path, Items: []MainReplyItem{{Number: 1, Text: "Review `" + path + "`"}}, After: "See " + path}
	body, anchors, reviews := reply.Compose()
	if strings.Contains(body, "/root/") || body != "Read fox.md\n\nReview `fox.md`\n\nSee fox.md" {
		t.Fatalf("unexpected body: %q", body)
	}
	if len(anchors) != 1 || body[:anchors[0].End] != "Read fox.md\n\nReview `fox.md`" || len(reviews) != 1 || reviews[0] != 1 {
		t.Fatalf("incorrect review anchors: %+v, %+v", anchors, reviews)
	}
}
