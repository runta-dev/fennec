package wrapped

import (
	"path/filepath"
	"strings"
)

// InDownloads lets automatic discovery skip the protected folder before probing it.
func InDownloads(home, path string) bool {
	if home == "" {
		return false
	}
	dir := filepath.Join(home, "Downloads")
	path = filepath.Clean(path)
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}
