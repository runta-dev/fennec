package owner

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var integrationPrivatePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`),
	regexp.MustCompile(`\b[0-9]{12,}\b|\b[0-9a-fA-F]{24,}\b`),
	regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`),
	regexp.MustCompile(`(?i)\b(?:gh[pousr]_|github_pat_|xox[baprs]-|sk-|AIza|lin_api_|ntn_)[a-z0-9_\-]{8,}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
	regexp.MustCompile(`[A-Za-z0-9_+=/-]{40,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)\b(?:[a-z0-9-]+\.)+(?:internal|corp|lan|local)\b`),
	regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`),
	regexp.MustCompile(`/(?:root|Users|home)/[A-Za-z0-9._-]+`),
	regexp.MustCompile(`(?i)(?:token|password|client_secret|api_key)\s*[=:]\s*["']?[a-z0-9_+/-]{16,}`),
}

func privateIntegrationContent(text string) bool {
	for _, pattern := range integrationPrivatePatterns {
		if pattern.MatchString(text) {
			return true
		}
	}
	for _, address := range regexp.MustCompile("https?://[^\\s`<>)]+").FindAllString(text, -1) {
		parsed, err := url.Parse(strings.TrimRight(address, ".,;"))
		if err != nil || parsed.Host != "mcp.notion.com" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" {
			return true
		}
	}
	for _, host := range regexp.MustCompile(`(?i)\b[a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:com|net|org|io|dev|app|ai|co|cloud)\b`).FindAllString(text, -1) {
		if host != "mcp.notion.com" {
			return true
		}
	}
	return false
}

func TestIntegrationGuidesRedacted(t *testing.T) {
	count := 0
	err := fs.WalkDir(integrationGuides, "integration-guides", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		count++
		data, err := integrationGuides.ReadFile(path)
		if err != nil {
			return err
		}
		if !strings.HasSuffix(path, ".md") || privateIntegrationContent(string(data)) {
			t.Errorf("%s: unexpected asset or private-data pattern; inspect locally without logging the match", path)
		}
		for _, link := range regexp.MustCompile(`\]\((references/[^)]+)\)`).FindAllStringSubmatch(string(data), -1) {
			if _, err := integrationGuides.ReadFile("integration-guides/" + link[1]); err != nil {
				t.Errorf("%s: broken reference %s", path, link[1])
			}
		}
		return nil
	})
	// FEN-903 moved the Fennec Analytics guide out of fennec-terminal.
	if err != nil || count != 8 {
		t.Fatalf("embedded inventory: %d files, %v", count, err)
	}
	t.Logf("checked %d embedded files: one skill and seven service references", count)
}

func TestIntegrationRedactionDetectsLeaks(t *testing.T) {
	for _, sample := range []string{
		"12345678-1234-1234-1234-123456789abc", "123456789012345678", strings.Repeat("ab", 16),
		"person@example.test", "ghp_" + strings.Repeat("x", 30), "eyJhbGciOiJub25lIn0.e30.signature",
		"-----BEGIN PRIVATE KEY-----", "api.private.internal", "10.20.30.40", "/Users/example/config",
		"api_key=" + strings.Repeat("a", 24), "https://private.example.test/project", "https://mcp.notion.com?token=private", "private.example.com",
	} {
		if !privateIntegrationContent(sample) {
			t.Error("redaction guard missed synthetic private content")
		}
	}
	if privateIntegrationContent("<ACCOUNT> <MAILBOX_ADDRESS> <GUILD_ID> https://mcp.notion.com ~/.fen/notion/config.json") {
		t.Fatal("placeholder or approved public endpoint rejected")
	}
}

func TestIntegrationKnowledgeNewProject(t *testing.T) {
	store, project := setup(t)
	tools := Tools{Store: store, Project: project.ID, Author: "test"}
	list, err := tools.Call("knowledge", json.RawMessage(`{"action":"list","query":"builtin/integrations"}`))
	if err != nil || strings.Count(list, integrationPrefix) != 8 || strings.Contains(list, "No note") {
		t.Fatalf("fresh project catalog: %q, %v", list, err)
	}
	for _, name := range []string{"SKILL.md", "references/discord.md", "references/linear.md", "references/notion.md", "references/github.md", "references/google-account.md", "references/google-docs.md", "references/email.md"} {
		args, _ := json.Marshal(map[string]string{"action": "read", "id": integrationPrefix + name})
		text, err := tools.Call("knowledge", args)
		if err != nil || len(text) < 100 {
			t.Fatalf("fresh project cannot read %s: %v", name, err)
		}
	}
	for _, action := range []string{"create", "append", "replace", "replace_section", "set", "history"} {
		args, _ := json.Marshal(map[string]string{"action": action, "id": integrationPrefix + "SKILL.md", "text": "overwrite", "why": "test"})
		if _, err := tools.Call("knowledge", args); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Fatalf("bundled content accepted %s: %v", action, err)
		}
	}
	for _, name := range []string{"../prompt.go", "references/../../knowledge.go", "/etc/passwd", "references/missing.md"} {
		if _, err := integrationKnowledge(integrationPrefix + name); err == nil {
			t.Fatalf("unexpected resource access: %s", name)
		}
	}
	if _, err := tools.Call("knowledge", json.RawMessage(`{"action":"create","id":"integration-settings","title":"Private integration settings","text":"Use the approved targets.","why":"test"}`)); err != nil {
		t.Fatalf("project knowledge stopped being editable: %v", err)
	}
}

func TestIntegrationSkillLoadsThroughOwnerLoop(t *testing.T) {
	store, project := setup(t)
	fake := newFakeMagpie(t)
	var step atomic.Int32
	fake.answer = func(_ *http.Request, request fakeRequest) map[string]any {
		switch step.Add(1) {
		case 1:
			encoded, _ := json.Marshal(request)
			if !strings.Contains(string(encoded), integrationPrefix+"SKILL.md") {
				t.Error("fresh owner prompt did not advertise bundled skill")
			}
			return toolAnswer([2]string{"knowledge", `{"action":"read","id":"builtin/integrations/SKILL.md"}`})
		case 2:
			if !strings.Contains(request.lastText(), "# Manage integrations") {
				t.Error("owner did not receive skill through its tool loop")
			}
			return toolAnswer([2]string{"knowledge", `{"action":"read","id":"builtin/integrations/references/notion.md"}`})
		case 3:
			if !strings.Contains(request.lastText(), "seen_databases") {
				t.Error("owner did not receive linked service reference")
			}
			return toolAnswer([2]string{"post", `{"text":"Bundled integration guidance loaded."}`}, [2]string{"finish", `{}`})
		default:
			return toolAnswer([2]string{"finish", `{}`})
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runOwner(t, ctx, Runner{Store: store, Magpie: fake.magpie(), Agenda: AgendaConfig{Off: true}})
	if _, err := store.PostMain(project.ID, "test", "Inspect the bundled Notion integration guidance.", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		channel, _ := store.Main(project.ID)
		for _, message := range channel.Messages {
			if message.Agent && message.Body == "Bundled integration guidance loaded." {
				return true
			}
		}
		return false
	})
	t.Log("fresh isolated project: owner prompt -> knowledge skill -> Notion reference -> channel reply")
}
