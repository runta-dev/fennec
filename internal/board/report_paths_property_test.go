package board

import (
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A composed owner reply never shows a cloud session workspace prefix, and
// every review anchor ends exactly where its item's paragraph ends.
func TestPropertyComposedRepliesHideWorkspacePaths(t *testing.T) {
	leaked := regexp.MustCompile(`/\.fen/[a-fA-F0-9]{32}/`)
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		piece := func() string {
			var b strings.Builder
			for range r.Intn(4) {
				b.WriteString(proptest.Printable(r, 12))
				if r.Intn(2) == 0 {
					path := fmt.Sprintf("%s/.fen/%032x/%s.%s", proptest.Pick(r, "/root", "/home/"+proptest.Word(r, 6), "~"), r.Uint64(), proptest.Word(r, 8), proptest.Pick(r, "md", "png", "html"))
					switch r.Intn(3) {
					case 0:
						path = "`" + path + "`"
					case 1:
						path = "[" + proptest.Word(r, 6) + "](" + proptest.Pick(r, "", "file://") + path + ")"
					}
					b.WriteString(" " + path + " ")
				}
			}
			return b.String()
		}
		reply := MainReply{Text: piece(), After: piece()}
		for range r.Intn(4) {
			reply.Items = append(reply.Items, MainReplyItem{Number: 1 + r.Intn(5), Text: piece()})
		}
		body, anchors, _ := reply.Compose()
		if leaked.MatchString(body) {
			t.Fatalf("reply %+v shows a workspace path: %q", reply, body)
		}
		var ends []int
		end := -2
		for _, block := range strings.Split(body, "\n\n") {
			end += 2 + len(block)
			ends = append(ends, end)
		}
		var want []ReviewItem
		block := 0
		if strings.TrimSpace(reply.Text) != "" {
			block++
		}
		for _, item := range reply.Items {
			if strings.TrimSpace(item.Text) == "" {
				continue
			}
			if !slices.ContainsFunc(want, func(a ReviewItem) bool { return a.Number == item.Number }) {
				want = append(want, ReviewItem{Number: item.Number, End: ends[block]})
			}
			block++
		}
		if !slices.Equal(anchors, want) {
			t.Fatalf("anchors %+v, want %+v in %q", anchors, want, body)
		}
	})
}
