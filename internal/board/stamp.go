package board

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProjectStamp changes whenever a project's requests change, or any
// project's settings (the owner agent names the other projects too): every
// write replaces a file by renaming it into its directory, which moves the
// directory's modification time. It costs a few stats, so the owner agent's
// runner can keep the board it describes cached between runs (FEN-314).
func (s Store) ProjectStamp(project string) string {
	var b strings.Builder
	stat := func(path string) {
		if info, err := os.Stat(path); err == nil {
			fmt.Fprintf(&b, "%d.%d;", info.ModTime().UnixNano(), info.Size())
		} else {
			b.WriteString("-;")
		}
	}
	dir := filepath.Join(s.root(), "projects")
	stat(dir)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		b.WriteString(e.Name())
		stat(filepath.Join(dir, e.Name(), "project.json"))
	}
	stat(filepath.Join(s.projectDir(project), "requests"))
	return b.String()
}
