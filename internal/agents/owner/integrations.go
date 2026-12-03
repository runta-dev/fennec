package owner

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed integration-guides
var integrationGuides embed.FS

const integrationPrefix = "builtin/integrations/"

func integrationKnowledge(id string) (string, error) {
	name := strings.TrimPrefix(id, integrationPrefix)
	if !fs.ValidPath(name) || !strings.HasPrefix(id, integrationPrefix) {
		return "", fmt.Errorf("invalid bundled integration guide %q", id)
	}
	data, err := integrationGuides.ReadFile("integration-guides/" + name)
	if err != nil {
		return "", fmt.Errorf("no bundled integration guide %q; knowledge action=list shows them", id)
	}
	return string(data), nil
}

func listIntegrationKnowledge(query string) string {
	var result strings.Builder
	fs.WalkDir(integrationGuides, "integration-guides", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := integrationGuides.ReadFile(path)
		if err != nil {
			return err
		}
		id := integrationPrefix + strings.TrimPrefix(path, "integration-guides/")
		search := strings.ToLower(id + " " + string(data))
		for _, word := range strings.Fields(strings.ToLower(query)) {
			if !strings.Contains(search, word) {
				return nil
			}
		}
		fmt.Fprintf(&result, "- %s — bundled integration best practices (read-only)\n", id)
		return nil
	})
	return result.String()
}
