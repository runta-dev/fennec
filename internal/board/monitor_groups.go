package board

import "strings"

func monitorService(w Watcher) (string, string) {
	if service := strings.TrimSpace(w.Service); service != "" {
		title := strings.TrimSpace(w.ServiceTitle)
		if title == "" {
			title = service
		}
		return service, title
	}
	switch w.Name {
	case "discord-server-monitor", "discord-personal-dm":
		return "discord", "Discord"
	case "google-docs":
		return "google-docs", "Google Docs"
	case "browser-keepalive-google":
		return "google-account", "Google Account"
	case "notion-monitor":
		return "notion", "Notion"
	}
	if w.Connection != "" || len(w.ConnectionParts) > 0 {
		return w.Name, w.Title
	}
	return "", ""
}
