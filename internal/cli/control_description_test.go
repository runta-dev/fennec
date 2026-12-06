package cli

import (
	"bytes"
	"encoding/json"
	"fennec/internal/control"
	"fennec/internal/terminalstream"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestDescribeControlLeavesHomeUntouched(t *testing.T) {
	var emptyDescription []byte
	for _, populated := range []bool{false, true} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
		if populated {
			for name, content := range map[string]string{
				".config/fennec/settings.json":               `{"theme":"dark","language":"en"}`,
				".local/share/fennec/audit/2000-01-01.jsonl": "{}\n",
				".config/fennec/credentials":                 "unreadable credentials are not needed",
			} {
				path := filepath.Join(home, name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
		snapshot := func() map[string]string {
			files := map[string]string{}
			err := filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() {
					files[path] = "directory"
					return nil
				}
				data, err := os.ReadFile(path)
				files[path] = string(data)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			return files
		}
		before := snapshot()
		var output bytes.Buffer
		if err := Run([]string{"describe-control"}, &output); err != nil {
			t.Fatal(err)
		}
		if after := snapshot(); !reflect.DeepEqual(before, after) {
			t.Fatalf("describe-control changed HOME: before=%v after=%v", before, after)
		}
		var description struct {
			Version          int      `json:"version"`
			TerminalProtocol int      `json:"terminal_protocol"`
			Methods          []string `json:"methods"`
		}
		if err := json.Unmarshal(output.Bytes(), &description); err != nil {
			t.Fatal(err)
		}
		if description.Version != control.Version || description.TerminalProtocol != terminalstream.ProtocolVersion || len(description.Methods) == 0 || !sort.StringsAreSorted(description.Methods) {
			t.Fatalf("invalid description: %s", output.Bytes())
		}
		if populated && !bytes.Equal(emptyDescription, output.Bytes()) {
			t.Fatal("control description depends on HOME contents")
		}
		emptyDescription = bytes.Clone(output.Bytes())
	}
}
