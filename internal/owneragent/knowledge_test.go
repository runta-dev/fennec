package owneragent

import (
	"encoding/json"
	"strings"
	"testing"

	"fennec/internal/board"
)

func TestKnowledgeTool(t *testing.T) {
	s, p := setup(t)
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	call := func(args string) (string, error) {
		t.Helper()
		return tools.Call("knowledge", json.RawMessage(args))
	}
	out, err := call(`{"action":"list"}`)
	if err != nil || !strings.HasPrefix(out, "- TASTE.md — TASTE.md (fixed)\n- GOAL.md — GOAL.md (fixed)\n") {
		t.Fatalf("list = %q, %v", out, err)
	}
	if _, err := call(`{"action":"append","id":"TASTE","section":"Wording","text":"- No vibe copy"}`); err == nil || !strings.Contains(err.Error(), "needs why") {
		t.Fatalf("an edit without why: %v", err)
	}
	out, err = call(`{"action":"append","id":"TASTE","section":"Wording","text":"- No vibe copy (FEN-445)","why":"#470: the person said 去掉 vibe 味"}`)
	if err != nil || out != "Added to TASTE.md › Wording (- No vibe copy (FEN-445)). Logged with your reason; the person sees the change in Knowledge." {
		t.Fatalf("append = %q, %v", out, err)
	}
	if _, err := call(`{"action":"append","id":"TASTE","section":"Design","text":"- no vibe copy (FEN-445)","why":"again"}`); err == nil || !strings.Contains(err.Error(), "already there") {
		t.Fatalf("duplicate: %v", err)
	}
	out, err = call(`{"action":"read","id":"taste.md"}`)
	if err != nil || !strings.Contains(out, "## Wording\n\n- No vibe copy (FEN-445)\n") || !strings.Contains(out, "# Recent changes\n") || !strings.Contains(out, "why: #470") {
		t.Fatalf("read = %q, %v", out, err)
	}
	if _, err := call(`{"action":"read","id":"nope"}`); err == nil || !strings.Contains(err.Error(), "no note") {
		t.Fatal(err)
	}
	if _, err := call(`{"action":"create","id":"decisions/x","title":"X","text":"body","why":"#1","sources":["NR-1"]}`); err != nil {
		t.Fatal(err)
	}
	out, _ = call(`{"action":"list","query":"body"}`)
	if out != "- decisions/x — X\n" {
		t.Fatalf("query = %q", out)
	}
	out, _ = call(`{"action":"history"}`)
	if !strings.Contains(out, "create decisions/x by owner agent: X — why: #1") || !strings.Contains(out, "append TASTE.md › Wording by owner agent") {
		t.Fatalf("history = %q", out)
	}
	if _, err := call(`{"action":"delete","id":"TASTE"}`); err == nil {
		t.Fatal("delete accepted")
	}
}

func TestTasteAndGoalShapeThePrompt(t *testing.T) {
	s, p := setup(t)
	r := Runner{Store: s}
	m, _ := s.PostMain(p.ID, "shiqimei", "hi", false)
	text := r.firstPrompt(p.ID, []board.MainMessage{m})
	if !strings.HasPrefix(text, "# The person's taste and the project's goals") || !strings.Contains(text, "## TASTE.md\n(empty so far)\n## GOAL.md\n(empty so far)\n") {
		t.Fatalf("first prompt:\n%s", text)
	}
	s.EditKnowledge(p.ID, board.KnowledgeEdit{ID: board.GoalDoc, Action: board.KnowledgeAppend, Section: "Current priorities", Text: "- Low idle CPU", Why: "w"})
	know := r.knowledgeContext(p.ID)
	if !strings.Contains(know, "## GOAL.md\n# Goal\n## What the project is for\n## Current priorities\n- Low idle CPU\n## Not now\n") || strings.Contains(know, "description:") {
		t.Fatalf("context:\n%s", know)
	}
	// A kept conversation gets them again only when they changed.
	c, _ := s.Main(p.ID)
	o := &ownerSession{board: r.boardContext(p.ID), knowledge: know, seen: m.ID}
	m2, _ := s.PostMain(p.ID, "shiqimei", "next", false)
	if next := r.nextPrompt(p.ID, o, c, []board.MainMessage{m2}, o.board); strings.Contains(next, "TASTE.md and GOAL.md changed") {
		t.Fatalf("unchanged knowledge sent again:\n%s", next)
	}
	s.EditKnowledge(p.ID, board.KnowledgeEdit{ID: board.TasteDoc, Action: board.KnowledgeAppend, Section: "Design", Text: "- Restrained UI", Why: "w"})
	if next := r.nextPrompt(p.ID, o, c, []board.MainMessage{m2}, o.board); !strings.Contains(next, "TASTE.md and GOAL.md changed") || !strings.Contains(next, "- Restrained UI") {
		t.Fatalf("changed knowledge not sent:\n%s", next)
	}
	// A long document is cut, with a pointer to the rest.
	s.EditKnowledge(p.ID, board.KnowledgeEdit{ID: board.TasteDoc, Action: board.KnowledgeAppend, Section: "Wording", Text: strings.Repeat("- a long entry about wording\n", 400), Why: "w"})
	if know := r.knowledgeContext(p.ID); len(know) > 2*maxDocPrompt || !strings.Contains(know, "knowledge action=read id=TASTE has the rest") {
		t.Fatalf("not cut: %d bytes", len(know))
	}
}

func TestSystemPromptNamesTheKnowledgeTool(t *testing.T) {
	sp := systemPrompt
	if !strings.Contains(sp, "- knowledge: ") || !strings.Contains(sp, "Taste and goals:") {
		t.Fatal("system prompt doesn't describe the knowledge tool")
	}
	found := false
	for _, tool := range ownerTools {
		if tool["function"].(map[string]any)["name"] == "knowledge" {
			found = true
		}
	}
	if !found {
		t.Fatal("knowledge tool not offered to the model")
	}
}
