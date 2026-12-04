package owner

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The owner agent is its own module (FEN-443). It knows the thread service
// only through Board and IngestionControl: of Fennec's packages it imports
// the board (its data types and Board's implementation), the ingestion
// types, telemetry (for its lifecycle traces, FEN-846) and integrationcatalog
// (project-local integration declarations, FEN-903), both leaf packages
// with no Fennec imports; never the scheduler, executors or runtimes.
func TestOwnerImportsOnlyTheBoardAndIngestionTypes(t *testing.T) {
	allowed := map[string]bool{"fennec/internal/board": true, "fennec/internal/ingestion": true, "fennec/internal/telemetry": true, "fennec/internal/integrationcatalog": true}
	files, _ := filepath.Glob("*.go")
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range f.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if strings.HasPrefix(path, "fennec/") && !allowed[path] {
				t.Errorf("%s imports %s; the owner agent reaches the thread service only through Deps", file, path)
			}
		}
	}
}

// Only the thread service's entry point starts the owner agent; the thread
// service's packages (board, threadscheduler, ingestion, …) never import it.
func TestOnlyTheServiceEntryPointImportsOwner(t *testing.T) {
	const self = "fennec/internal/agents/owner"
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root not found at %s: %v", root, err)
	}
	importers := map[string]bool{}
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); name == "testdata" || name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			dir, _ := filepath.Rel(root, filepath.Dir(path))
			if dir == filepath.FromSlash("internal/agents/owner") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return nil // not ours to check
			}
			for _, spec := range f.Imports {
				if p, _ := strconv.Unquote(spec.Path.Value); p == self {
					importers[filepath.ToSlash(dir)] = true
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for dir := range importers {
		if dir != "cmd/fennec-terminal" {
			t.Errorf("%s imports the owner agent; hand it what it needs through owner.Deps in cmd/fennec-terminal instead", dir)
		}
	}
	if !importers["cmd/fennec-terminal"] {
		t.Error("cmd/fennec-terminal no longer starts the owner agent")
	}
}

// telemetry and integrationcatalog are allowed to the owner agent only as
// leaves (FEN-828): neither may import a Fennec package, or the owner could
// reach the thread service through it.
func TestOwnerLeafImportsStayLeaves(t *testing.T) {
	for _, dir := range []string{"telemetry", "integrationcatalog"} {
		files, _ := filepath.Glob("../../" + dir + "/*.go")
		if len(files) == 0 {
			t.Fatalf("internal/%s not found", dir)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, spec := range f.Imports {
				if path, _ := strconv.Unquote(spec.Path.Value); strings.HasPrefix(path, "fennec/") {
					t.Errorf("%s/%s imports %s; it must stay a leaf for the owner agent to use it", dir, filepath.Base(file), path)
				}
			}
		}
	}
}
