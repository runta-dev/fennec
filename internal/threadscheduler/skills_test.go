package threadscheduler

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func writeSkill(t *testing.T, path, head string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(head), 0o644); err != nil {
		t.Fatal(err)
	}
}

// FEN-260: `$` in the New Request box lists the picked agent's skills.
func TestAgentSkills(t *testing.T) {
	if board.Skills == nil {
		t.Fatal("board.Skills is not set")
	}
	home := t.TempDir()
	native := filepath.Join(home, ".local/fennec/native")
	writeSkill(t, filepath.Join(native, "claude/skills/pdf/SKILL.md"), "---\nname: pdf\ndescription: \"Read and fill PDFs\"\n---\nbody\n")
	writeSkill(t, filepath.Join(native, "claude/plugins/cache/mk/tools/1.0.0/skills/lint/SKILL.md"), "---\nname: lint\ndescription: Lint code\n---\n")
	writeSkill(t, filepath.Join(home, "repos/acme/app/.claude/skills/release/SKILL.md"), "---\ndescription: Ship it\n---\n")
	writeSkill(t, filepath.Join(home, "repos/acme/app/.claude/skills/pdf/SKILL.md"), "---\nname: pdf\ndescription: project pdf\n---\n")
	writeSkill(t, filepath.Join(native, "codex/skills/.system/imagegen/SKILL.md"), "---\nname: imagegen\ndescription: Images\n---\n")
	writeSkill(t, filepath.Join(home, ".agents/skills/shared/SKILL.md"), "no front matter\n")
	writeSkill(t, filepath.Join(home, ".agents/skills/bad/SKILL.md"), "---\nname: bad name!\n---\n")

	p := board.Project{Repository: "acme/app"}
	got := agentSkills(context.Background(), home, "claude", p).([]skill)
	want := []skill{
		{Name: "pdf", Description: "project pdf", Source: "project"},
		{Name: "release", Description: "Ship it", Source: "project"},
		{Name: "shared", Source: "user"},
		{Name: "tools:lint", Description: "Lint code", Source: "plugin"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("claude:\n got %+v\nwant %+v", got, want)
	}
	got = agentSkills(context.Background(), home, "codex", board.Project{Repository: "https://github.com/acme/app.git"}).([]skill)
	want = []skill{{Name: "imagegen", Description: "Images", Source: "user"}, {Name: "shared", Source: "user"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("codex:\n got %+v\nwant %+v", got, want)
	}
}

func TestProjectCheckout(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "repos/acme/app"), 0o755)
	for _, r := range []string{"acme/app", "github.com/acme/app", "https://github.com/acme/app.git", "git@github.com:acme/app.git"} {
		if projectCheckout(home, r) == "" {
			t.Errorf("%q: no checkout", r)
		}
	}
	for _, r := range []string{"", "app", "acme/other", "../..", "acme/.."} {
		if got := projectCheckout(home, r); got != "" {
			t.Errorf("%q: got %q", r, got)
		}
	}
}

// stubAgent is a command that ignores its input and prints lines.
func stubAgent(t *testing.T, lines ...string) *exec.Cmd {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", `cat >/dev/null & cat "$0"`, path)
	cmd.Dir = t.TempDir()
	return cmd
}

// FEN-271: Claude Code's own list, built-in skills included.
func TestClaudeSkills(t *testing.T) {
	cmd := stubAgent(t,
		`not json`,
		`{"type":"control_response","response":{"response":{"commands":[{"name":"simplify","description":"Review the changed code","builtin":true},{"name":"clear","description":"Start over","builtin":true},{"name":"release","description":"Ship it (project)"},{"name":"pdf","description":"Read PDFs (user)"}]}}}`,
		`{"type":"system","subtype":"init","skills":["release","pdf","simplify","anthropic-skills:xlsx"]}`,
		`{"type":"system","subtype":"commands_changed","commands":[{"name":"xlsx","description":"Spreadsheets\nmore (claude.ai sync)","aliases":["anthropic-skills:xlsx"]}]}`,
		`{"type":"result","subtype":"success"}`,
	)
	got, err := claudeSkills(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	want := []skill{
		{Name: "release", Description: "Ship it", Source: "project"},
		{Name: "pdf", Description: "Read PDFs", Source: "user"},
		{Name: "simplify", Description: "Review the changed code", Source: "built-in"},
		{Name: "anthropic-skills:xlsx", Description: "Spreadsheets", Source: "plugin"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if _, err := claudeSkills(context.Background(), stubAgent(t, `{"type":"result"}`)); err == nil {
		t.Fatal("no init message: want an error")
	}
}

// FEN-271: Codex's `skills/list`, as Codex CLI and desktop show it.
func TestCodexSkills(t *testing.T) {
	cmd := stubAgent(t,
		`{"id":1,"result":{}}`,
		`{"id":2,"result":{"data":[{"cwd":"/x","skills":[`+
			`{"name":"skill-installer","description":"long","scope":"system","enabled":true,"interface":{"shortDescription":"Install curated skills"}},`+
			`{"name":"deploy","description":"Deploy it","scope":"repo","enabled":true},`+
			`{"name":"mine","description":"Mine","scope":"user","enabled":true},`+
			`{"name":"off","description":"Off","scope":"user","enabled":false},`+
			`{"name":"sites:remix","description":"Remix a Site","scope":"user","enabled":true}]}]}}`,
	)
	got, err := codexSkills(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	sortSkills(got)
	want := []skill{
		{Name: "deploy", Description: "Deploy it", Source: "project"},
		{Name: "mine", Description: "Mine", Source: "user"},
		{Name: "sites:remix", Description: "Remix a Site", Source: "plugin"},
		{Name: "skill-installer", Description: "Install curated skills", Source: "built-in"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if _, err := codexSkills(context.Background(), stubAgent(t, `{"id":2,"error":{"message":"nope"}}`)); err == nil {
		t.Fatal("error answer: want an error")
	}
}

func TestProjectAgentSkillsForEveryAgent(t *testing.T) {
	home := t.TempDir()
	writeSkill(t, filepath.Join(home, "repos/acme/app/.agent/skills/discord/SKILL.md"), "---\nname: discord\ndescription: Read conversations\n---\n")
	for _, agent := range []string{"codex", "claude", "agy"} {
		got := agentSkills(context.Background(), home, agent, board.Project{Repository: "acme/app"}).([]skill)
		want := []skill{{Name: "discord", Description: "Read conversations", Source: "project"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %+v, want %+v", agent, got, want)
		}
	}
}

func TestProjectAgentSkillsSurviveNativeListing(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "repos/acme/app")
	writeSkill(t, filepath.Join(repo, ".agent/skills/discord/SKILL.md"), "---\nname: discord\ndescription: Read conversations\n---\n")
	for _, agent := range []string{"codex", "claude"} {
		for _, native := range []string{"true", "false"} {
			key := agent + "\x00" + native + "\x00" + repo
			skillProbeCache.Lock()
			skillProbeCache.lists[key] = skillProbeEntry{at: time.Now(), list: []skill{{Name: "native", Source: "built-in"}}}
			skillProbeCache.Unlock()
			t.Cleanup(func() {
				skillProbeCache.Lock()
				delete(skillProbeCache.lists, key)
				skillProbeCache.Unlock()
			})
		}
		got := agentSkills(context.Background(), home, agent, board.Project{Repository: "acme/app"}).([]skill)
		want := []skill{{Name: "discord", Description: "Read conversations", Source: "project"}, {Name: "native", Source: "built-in"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %+v, want %+v", agent, got, want)
		}
	}
}
