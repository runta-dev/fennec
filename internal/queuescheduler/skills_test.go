package queuescheduler

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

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
