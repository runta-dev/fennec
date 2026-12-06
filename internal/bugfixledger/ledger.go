// Package bugfixledger reads the ledger that maps historical bug-fix commits
// to the property tests that cover them, or to the reason none can.
//
// Each docs/bugfix-property-tests/entries/*.tsv line holds six tab-separated
// fields: commit prefix, status, Go package, test name, mutation patch and
// note. Blank lines and lines starting with # are ignored.
package bugfixledger

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Status values: "property" (a property test covers the fix), "live-bug" (a
// skipped property test records a counterexample on main), or "skip:<reason>".
type Entry struct {
	Commit   string
	Status   string
	Package  string
	Test     string
	Mutation string
	Note     string
	Source   string
}

// Proven reports whether the entry carries a test that the proof run must
// execute against a mutated and a clean tree.
func (e Entry) Proven() bool {
	return e.Status == "property" || e.Status == "live-bug"
}

// Load returns the entries of every *.tsv file in dir keyed by commit prefix.
func Load(dir string) (map[string][]Entry, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.tsv"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	out := map[string][]Entry{}
	for _, file := range files {
		if err := loadFile(file, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func loadFile(file string, out map[string][]Entry) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 6 {
			return fmt.Errorf("%s:%d: want 6 tab-separated fields, got %d", file, n, len(fields))
		}
		e := Entry{Commit: fields[0], Status: fields[1], Package: fields[2], Test: fields[3], Mutation: fields[4], Note: fields[5], Source: fmt.Sprintf("%s:%d", filepath.Base(file), n)}
		if err := e.validate(); err != nil {
			return fmt.Errorf("%s:%d: %w", file, n, err)
		}
		out[e.Commit] = append(out[e.Commit], e)
	}
	return sc.Err()
}

func (e Entry) validate() error {
	if len(e.Commit) < 7 {
		return fmt.Errorf("commit prefix %q is shorter than 7 characters", e.Commit)
	}
	switch {
	case e.Status == "property":
		if e.Package == "" || e.Test == "" || e.Mutation == "" || e.Mutation == "-" {
			return fmt.Errorf("property entry needs a package, a test and a mutation patch")
		}
	case e.Status == "live-bug":
		if e.Package == "" || e.Test == "" || e.Note == "" {
			return fmt.Errorf("live-bug entry needs a package, a test and the counterexample in the note")
		}
	case strings.HasPrefix(e.Status, "skip:") && len(e.Status) > len("skip:"):
		if e.Note == "" {
			return fmt.Errorf("skip entry needs a reason in the note field")
		}
	default:
		return fmt.Errorf("unknown status %q", e.Status)
	}
	return nil
}
