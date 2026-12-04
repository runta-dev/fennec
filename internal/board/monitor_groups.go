package board

import (
	"slices"
	"strings"

	"fennec/internal/integrationcatalog"
)

type MonitorIntegration struct {
	ID      string           `json:"id"`
	Title   string           `json:"title"`
	Members []string         `json:"members"`
	Face    WatcherFace      `json:"face"`
	Parts   IntegrationParts `json:"parts"`
}

type IntegrationParts struct {
	Credentials IntegrationPart `json:"credentials"`
	Events      IntegrationPart `json:"events"`
	Tools       IntegrationPart `json:"tools"`
}

type IntegrationPart struct {
	State string   `json:"state"`
	Items []string `json:"items,omitempty"`
}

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

func (list IngestionList) groupIntegrations() IngestionList {
	return list.groupIntegrationsWithTools(nil)
}

func (list IngestionList) groupIntegrationsWithTools(localTools map[string][]string) IngestionList {
	list.Integrations = nil
	indices := map[string]int{}
	for _, status := range list.Ingestions {
		face, exists := list.Faces[status.Name]
		if !exists || status.Builtin || face.State == "retired" || status.Health == "retired" || face.Service == "" {
			continue
		}
		index, exists := indices[face.Service]
		if !exists {
			index = len(list.Integrations)
			indices[face.Service] = index
			summary := face
			summary.ConnectionParts = nil
			summary.Connection = ""
			list.Integrations = append(list.Integrations, MonitorIntegration{ID: face.Service, Title: face.ServiceTitle, Face: summary})
		}
		group := &list.Integrations[index]
		group.Members = append(group.Members, status.Name)
		if group.Face.Icon == "" {
			group.Face.Icon = face.Icon
		}
		if strings.TrimSpace(group.Face.What) == "" {
			group.Face.What = face.What
		}
		parts := face.ConnectionParts
		if len(parts) == 0 && face.Connection != "" {
			parts = []ConnectionPart{{Name: status.Title, State: face.Connection}}
		}
		for _, part := range parts {
			found := false
			for partIndex, existing := range group.Face.ConnectionParts {
				if existing.Name == part.Name {
					group.Face.ConnectionParts[partIndex].State = overallConnection([]ConnectionPart{existing, part})
					found = true
					break
				}
			}
			if !found {
				group.Face.ConnectionParts = append(group.Face.ConnectionParts, part)
			}
		}
		if len(group.Face.ConnectionParts) > 0 {
			group.Face.Connection = overallConnection(group.Face.ConnectionParts)
		}
	}
	for index := range list.Integrations {
		group := &list.Integrations[index]
		eventState := "disconnected"
		eventsApplicable := false
		for _, status := range list.Ingestions {
			if !slices.Contains(group.Members, status.Name) {
				continue
			}
			if list.Faces[status.Name].Events == "not_applicable" {
				continue
			}
			eventsApplicable = true
			if status.Health == "ok" && eventState != "error" {
				eventState = "connected"
			}
			if status.Health == "down" || status.Health == "suspicious" {
				eventState = "error"
			}
		}
		if !eventsApplicable && len(group.Members) > 0 {
			eventState = "not_applicable"
		}
		tools := integrationcatalog.Tools(group.ID)
		if len(tools) == 0 && len(localTools) > 0 {
			tools = localTools[group.ID]
		}
		toolState := "disconnected"
		if len(tools) > 0 {
			toolState = "connected"
		}
		credentialState := group.Face.Connection
		if credentialState == "" {
			credentialState = "disconnected"
		}
		group.Parts = IntegrationParts{
			Credentials: IntegrationPart{State: credentialState},
			Events:      IntegrationPart{State: eventState},
			Tools:       IntegrationPart{State: toolState, Items: tools},
		}
	}
	return list
}
