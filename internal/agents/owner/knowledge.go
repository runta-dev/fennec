package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"fennec/internal/board"
)

// Knowledge (FEN-449): the owner agent reads and keeps up the project's
// knowledge bundle, above all its two fixed documents, TASTE.md (how the
// person likes things done) and AGENDA.md (FEN-470, in place of GOAL.md:
// the project's direction, what is in focus, routines, loose ends, what is
// not now; the owner agent works from it). Both are in every first prompt (knowledgeContext), so they
// shape what it does; a kept conversation is given them again only when
// they changed. Edits are targeted (board.EditKnowledge): nothing rewrites a
// whole document, each edit is logged with its reason, and the text before
// it is kept.
//
// FEN-454: above both sits the global TASTE (id GLOBAL_TASTE), the
// account's TASTE.md shared by every project: preferences that hold
// wherever the person works (authorisation, the way work is done,
// wording). It comes first in the prompt; the project's TASTE.md wins
// where they differ.

var knowledgeTool = map[string]any{
	"name":        "knowledge",
	"description": "Read/edit project knowledge. Fixed GLOBAL_TASTE, TASTE and AGENDA follow the system's Taste and agenda rules. list: ids/titles, optionally filtered by query, including read-only builtin/integrations guides; read: full note and recent changes, or a bundled skill/reference; history: edits/reasons, optionally by id. append adds text under section (creates missing heading); replace swaps unique exact old for text (empty removes); replace_section rewrites a section; set changes metadata (status=deprecated retires); create adds a note. Edits require why and are logged visibly. Duplicate entries are refused. Notes cannot be deleted; fixed notes cannot be renamed.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":      map[string]any{"type": "string", "enum": []string{"list", "read", "history", "append", "replace", "replace_section", "set", "create"}},
			"id":          map[string]any{"type": "string", "description": "The note: GLOBAL_TASTE, TASTE, AGENDA, or a note's id from list (lowercase words with dashes, optionally in a folder, e.g. decisions/no-toasts)."},
			"query":       map[string]any{"type": "string", "description": "list: only notes whose title, description or text contain all these words."},
			"section":     map[string]any{"type": "string", "description": "append, replace_section: the heading of the section, without the #s."},
			"text":        map[string]any{"type": "string", "description": "append: what to add, Markdown, concise (one line per entry, in the person's language or their own words). replace: the new passage. replace_section: the section's new content. create: the note's body."},
			"old":         map[string]any{"type": "string", "description": "replace: the exact passage to replace, copied from read; it must occur once."},
			"why":         map[string]any{"type": "string", "description": "Edits: why, in one line, with where it came from (e.g. \"#512: the person said …\", \"FEN-445 review\")."},
			"title":       map[string]any{"type": "string", "description": "create, set: the note's title."},
			"description": map[string]any{"type": "string", "description": "create, set: one line saying what the note holds."},
			"type":        map[string]any{"type": "string", "description": "create, set: the kind of note, e.g. Decision, Playbook, Note."},
			"status":      map[string]any{"type": "string", "description": "set: deprecated retires a note that turned out wrong; empty leaves it."},
			"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"sources":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "create, set: threads or messages it comes from, e.g. FEN-12."},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

// ownerBy is who the owner agent's knowledge edits are by.
const ownerBy = "owner agent"

type knowledgeInput struct {
	Action, ID, Query, Section, Text, Old, Why string
	Title, Description, Type, Status           string
	Tags, Sources                              []string
}

func (t Tools) knowledge(raw json.RawMessage) (string, error) {
	var in knowledgeInput
	if json.Unmarshal(raw, &in) != nil {
		return "", errors.New("invalid arguments")
	}
	if strings.HasPrefix(in.ID, integrationPrefix) {
		if in.Action != "read" {
			return "", errors.New("bundled integration guides are read-only; record project-specific decisions in project knowledge")
		}
		return integrationKnowledge(in.ID)
	}
	switch in.Action {
	case "list":
		list, err := t.Store.Knowledge(t.Project)
		if err != nil {
			return "", err
		}
		projectNotes := listKnowledge(list, in.Query)
		bundled := listIntegrationKnowledge(in.Query)
		if bundled != "" && !strings.HasPrefix(projectNotes, "- ") {
			return bundled, nil
		}
		return projectNotes + bundled, nil
	case "read":
		if strings.TrimSpace(in.ID) == "" {
			return "", errors.New("read needs id")
		}
		c, text, err := t.Store.KnowledgeDoc(t.Project, in.ID)
		if errors.Is(err, board.ErrNotFound) {
			return "", fmt.Errorf("no note %q; action=list shows them", in.ID)
		}
		if err != nil {
			return "", err
		}
		var b strings.Builder
		b.WriteString(text)
		if c.ID == board.AgendaDoc {
			fmt.Fprintf(&b, "\n\nreview_revision: %s\n", board.AgendaReviewRevision(c.Body))
		}
		if changes, err := t.Store.KnowledgeChanges(t.Project, c.ID); err == nil && len(changes) > 0 {
			b.WriteString("\n\n# Recent changes\n")
			writeChanges(&b, changes, 5, t.zone())
		}
		return b.String(), nil
	case "history":
		changes, err := t.Store.KnowledgeChanges(t.Project, in.ID)
		if err != nil {
			return "", err
		}
		if len(changes) == 0 {
			return "No edits logged yet.", nil
		}
		var b strings.Builder
		writeChanges(&b, changes, 20, t.zone())
		return b.String(), nil
	case board.KnowledgeAppend, board.KnowledgeReplace, board.KnowledgeReplaceSection, board.KnowledgeSet, board.KnowledgeCreate:
		if strings.TrimSpace(in.ID) == "" {
			return "", errors.New(in.Action + " needs id")
		}
		if strings.TrimSpace(in.Why) == "" {
			return "", errors.New(in.Action + " needs why: what the person said or did that this records, and where (message #N or thread)")
		}
		e := board.KnowledgeEdit{ID: in.ID, Action: in.Action, Section: in.Section, Text: in.Text, Old: in.Old,
			Type: in.Type, Title: in.Title, Description: in.Description, Status: in.Status, Why: in.Why, By: ownerBy}
		var probe struct{ Tags, Sources *[]string }
		json.Unmarshal(raw, &probe)
		if probe.Tags != nil {
			e.Tags = append([]string{}, in.Tags...)
		}
		if probe.Sources != nil {
			e.Sources = append([]string{}, in.Sources...)
		}
		c, change, err := t.Store.EditKnowledge(t.Project, e)
		if err != nil {
			return "", err
		}
		where := docName(c.ID)
		if change.Section != "" {
			where += " › " + change.Section
		}
		verb := map[string]string{board.KnowledgeAppend: "Added to", board.KnowledgeReplace: "Edited", board.KnowledgeReplaceSection: "Rewrote",
			board.KnowledgeSet: "Updated", board.KnowledgeCreate: "Created"}[in.Action]
		return fmt.Sprintf("%s %s (%s). Logged with your reason; the person sees the change in Knowledge.", verb, where, change.Summary), nil
	}
	return "", errors.New("action is list, read, history, append, replace, replace_section, set or create")
}

// docName is how a note is named to the agent: TASTE.md, GLOBAL_TASTE, or
// its id.
func docName(id string) string {
	if id == board.GlobalTasteDoc {
		return id
	}
	if board.IsFixedKnowledge(id) {
		return id + ".md"
	}
	return id
}

func listKnowledge(list []board.Concept, query string) string {
	words := strings.Fields(strings.ToLower(query))
	var b strings.Builder
	n := 0
	for _, c := range list {
		hay := strings.ToLower(c.ID + " " + c.Title + " " + c.Description + " " + c.Body)
		match := true
		for _, w := range words {
			match = match && strings.Contains(hay, w)
		}
		if !match {
			continue
		}
		n++
		fmt.Fprintf(&b, "- %s — %s", docName(c.ID), oneLine(c.Title, 100))
		if c.Global {
			b.WriteString(" (fixed; shared by all projects)")
		} else if c.Fixed {
			b.WriteString(" (fixed)")
		}
		if c.Status == "deprecated" {
			b.WriteString(" (deprecated)")
		}
		b.WriteString("\n")
	}
	if n == 0 {
		if query != "" {
			return fmt.Sprintf("No note matches %q.", query)
		}
		return "No notes yet."
	}
	return b.String()
}

// writeChanges writes the newest max of changes, newest first.
func writeChanges(b *strings.Builder, changes []board.KnowledgeChange, max int, loc *time.Location) {
	for i := len(changes) - 1; i >= 0 && i >= len(changes)-max; i-- {
		c := changes[i]
		where := docName(c.ID)
		if c.Section != "" {
			where += " › " + c.Section
		}
		fmt.Fprintf(b, "- %s %s %s by %s: %s", stamp(c.At, loc, "2006-01-02 15:04"), c.Action, where, c.By, c.Summary)
		if c.Why != "" {
			fmt.Fprintf(b, " — why: %s", c.Why)
		}
		b.WriteString("\n")
	}
}

// maxDocPrompt caps each fixed document in the prompt; the agent reads the
// rest with the knowledge tool.
const maxDocPrompt = 6000

type knowledgeDocument struct {
	id, source, prompt string
}

// knowledgeContext is the global TASTE, TASTE.md and AGENDA.md for the
// prompt: their bodies without front matter or blank lines, each capped.
// Reading them costs three small file reads per run.
func (r Runner) knowledgeContext(project string) string {
	var b strings.Builder
	for _, document := range r.knowledgeDocuments(project) {
		b.WriteString(document.prompt)
	}
	return b.String()
}

func (r Runner) knowledgeDocuments(project string) []knowledgeDocument {
	var documents []knowledgeDocument
	for _, id := range append([]string{board.GlobalTasteDoc}, board.FixedKnowledge...) {
		var b strings.Builder
		c, _, err := r.Store.KnowledgeDoc(project, id)
		if err != nil {
			continue
		}
		var lines []string
		entries := 0
		for _, l := range strings.Split(c.Body, "\n") {
			t := strings.TrimRight(l, " \t")
			if strings.TrimSpace(t) == "" {
				continue
			}
			if !strings.HasPrefix(t, "#") {
				entries++
			}
			lines = append(lines, t)
		}
		switch id {
		case board.GlobalTasteDoc:
			b.WriteString("## GLOBAL_TASTE (the person's taste in all their projects)\n")
		case board.TasteDoc:
			b.WriteString("## TASTE.md (this project's own taste; it wins over GLOBAL_TASTE where they differ)\n")
		case board.AgendaDoc:
			b.WriteString("## AGENDA.md (your agenda for this project)\n")
		default:
			fmt.Fprintf(&b, "## %s.md\n", id)
		}
		if entries == 0 {
			b.WriteString("(empty so far)\n")
			documents = append(documents, knowledgeDocument{id, c.Body, b.String()})
			continue
		}
		text := strings.Join(lines, "\n")
		if len(text) > maxDocPrompt {
			cut := strings.LastIndexByte(text[:maxDocPrompt], '\n')
			if cut < 0 {
				cut = maxDocPrompt
			}
			text = strings.ToValidUTF8(text[:cut], "") + fmt.Sprintf("\n… (cut; knowledge action=read id=%s has the rest)", id)
		}
		b.WriteString(text + "\n")
		documents = append(documents, knowledgeDocument{id, c.Body, b.String()})
	}
	return documents
}

func (r Runner) knowledgeDelta(project string, previous []knowledgeDocument) string {
	prevByID := make(map[string]knowledgeDocument, len(previous))
	for _, old := range previous {
		prevByID[old.id] = old
	}
	var changed strings.Builder
	for _, document := range r.knowledgeDocuments(project) {
		old, had := prevByID[document.id]
		if had && old == document {
			continue
		}
		if had && old.prompt == document.prompt {
			// FEN-604: change was outside the prompt excerpt; do not resend
			// the identical 6 KB excerpt.
			head, _, _ := strings.Cut(document.prompt, "\n")
			fmt.Fprintf(&changed, "%s\n(Changed outside the excerpt; knowledge action=read id=%s has the complete current text.)\n", head, document.id)
			continue
		}
		if had && !strings.Contains(old.prompt, "(empty so far)") && !strings.Contains(document.prompt, "(empty so far)") {
			if diff := knowledgePromptDiff(old.prompt, document.prompt); diff != "" && len(diff) < len(document.prompt)/2 {
				changed.WriteString(diff)
				continue
			}
		}
		changed.WriteString(document.prompt)
	}
	return changed.String()
}

// knowledgePromptDiff returns a compact line-level diff between two prompt
// excerpts (keeping the document heading and nearest section heading for each
// changed line) so a one-line AGENDA/TASTE edit does not resend 6 KB (FEN-604).
func knowledgePromptDiff(oldPrompt, newPrompt string) string {
	oldLines := strings.Split(strings.TrimRight(oldPrompt, "\n"), "\n")
	newLines := strings.Split(strings.TrimRight(newPrompt, "\n"), "\n")
	if len(oldLines) == 0 || len(newLines) == 0 {
		return ""
	}
	head := newLines[0]
	oldCounts := make(map[string]int, len(oldLines))
	for _, l := range oldLines[1:] {
		oldCounts[l]++
	}
	newCounts := make(map[string]int, len(newLines))
	for _, l := range newLines[1:] {
		newCounts[l]++
	}
	var removed, added []string
	oldRemaining := make(map[string]int, len(newCounts))
	for k, v := range newCounts {
		oldRemaining[k] = v
	}
	for _, l := range oldLines[1:] {
		if oldRemaining[l] > 0 {
			oldRemaining[l]--
		} else {
			removed = append(removed, l)
		}
	}
	newRemaining := make(map[string]int, len(oldCounts))
	for k, v := range oldCounts {
		newRemaining[k] = v
	}
	section := ""
	lastAddedSection := ""
	for _, l := range newLines[1:] {
		if strings.HasPrefix(l, "#") {
			section = l
		}
		if newRemaining[l] > 0 {
			newRemaining[l]--
		} else {
			if section != "" && section != lastAddedSection && section != l {
				added = append(added, section)
				lastAddedSection = section
			}
			added = append(added, "+ "+l)
		}
	}
	if len(removed) == 0 && len(added) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (changed lines since your last turn; unchanged lines still apply)\n", head)
	for _, l := range removed {
		fmt.Fprintf(&b, "- %s\n", l)
	}
	for _, l := range added {
		b.WriteString(l + "\n")
	}
	return b.String()
}

func init() {
	toolList = append(toolList, knowledgeTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": knowledgeTool["name"], "description": knowledgeTool["description"], "parameters": knowledgeTool["inputSchema"],
	}})
}
