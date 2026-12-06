package bugfixledger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadValidatesEntries(t *testing.T) {
	for _, tc := range []struct {
		line, err string
	}{
		{"abc1234\tproperty\tinternal/x\tTestP\tabc1234.patch\tnote", ""},
		{"abc1234\tlive-bug\tinternal/x\tTestP\t-\tcounterexample", ""},
		{"abc1234\tskip:ui-copy\t\t\t\twording only", ""},
		{"abc1234\tproperty\tinternal/x\tTestP\t-\tnote", "mutation patch"},
		{"abc1234\tlive-bug\tinternal/x\tTestP\t-\t", "counterexample"},
		{"abc1234\tskip:ui\t\t\t\t", "reason"},
		{"abc12\tskip:ui\t\t\t\tx", "shorter than 7"},
		{"abc1234\tdone\t\t\t\tx", "unknown status"},
		{"abc1234\tproperty", "6 tab-separated fields"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.tsv"), []byte("# comment\n\n"+tc.line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		entries, err := Load(dir)
		if tc.err == "" {
			if err != nil || len(entries["abc1234"]) != 1 {
				t.Fatalf("%q: %v %v", tc.line, entries, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Fatalf("%q: error %v, want %q", tc.line, err, tc.err)
		}
	}
}
