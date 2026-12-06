package preview

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// A workspace file registers whether its path, or the home it lives under,
// is spelled through a symlinked alias or physically, while a link that
// leaves the workspace is still refused.
func TestPropertyHomeAliasesDoNotLookLikeWorkspaceEscapes(t *testing.T) {
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		root := t.TempDir()
		home := filepath.Join(root, "physical-home")
		session := proptest.Pick(r, "amber-cedar", "blue-fox", "cedar-maple")
		workspace := filepath.Join(home, ".fen", session)
		var dirs []string
		for range r.Intn(3) {
			dirs = append(dirs, proptest.Word(r, 8))
		}
		name := proptest.Word(r, 12) + proptest.Pick(r, ".txt", ".md", ".html")
		rel := filepath.Join(append(dirs, name)...)
		if err := os.MkdirAll(filepath.Join(workspace, filepath.Dir(rel)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workspace, rel), []byte(proptest.Text(r, 40)), 0o600); err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(root, "home-alias")
		if err := os.Symlink(home, alias); err != nil {
			t.Fatal(err)
		}
		physical, err := filepath.EvalSymlinks(workspace)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range []string{alias, home} {
			for _, source := range []string{filepath.Join(physical, rel), filepath.Join(alias, ".fen", session, rel), filepath.Join(home, ".fen", session, rel)} {
				if _, err := (Store{Home: h}).Register(session, source, ""); err != nil {
					t.Fatalf("home %s rejected %s: %v", h, source, err)
				}
			}
		}
		t.Chdir(filepath.Join(physical, filepath.Dir(rel)))
		var output bytes.Buffer
		if err := Command(alias, []string{name}, &output); err != nil {
			t.Fatalf("relative %s from %s: %v", name, filepath.Dir(rel), err)
		}
		if parts := Parse(output.String()); len(parts) != 1 || parts[0].Session != session {
			t.Fatalf("relative %s printed %q", name, output.String())
		}
		outside := filepath.Join(home, "private.txt")
		if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(workspace, "escape-"+name)
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{outside, link, filepath.Join(alias, ".fen", session, "escape-"+name)} {
			if _, err := (Store{Home: alias}).Register(session, path, ""); err == nil {
				t.Fatalf("accepted workspace escape %s", path)
			}
		}
	})
}
