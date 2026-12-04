package board

import (
	"fennec/internal/ingestion"
	"testing"
)

func TestMonitorGroupsUseMetadataAndExcludeArchived(t *testing.T) {
	declarations := WatcherFile{Watchers: []Watcher{
		{Name: "one", Service: "chat", ServiceTitle: "Team chat", ConnectionParts: []ConnectionPart{{Name: "Bot", State: "connected"}}},
		{Name: "two", Service: "chat", ServiceTitle: "Team chat", What: "Server and personal DMs", ConnectionParts: []ConnectionPart{{Name: "Personal messages", State: "reauth"}}},
		{Name: "archived", Service: "chat", State: WatcherRetired, Connection: "error"},
		{Name: "other", Title: "Storage", Connection: "connected"},
		{Name: "nightly", Title: "Nightly build"},
		{Name: "pending", Service: "calendar", ServiceTitle: "Calendar"},
	}}
	feed := IngestionFeed{}
	for _, declaration := range declarations.Watchers {
		feed.Ingestions = append(feed.Ingestions, ingestion.Status{Name: declaration.Name, Title: declaration.Title})
	}
	feed.Ingestions = append(feed.Ingestions, ingestion.Status{Name: "system"})
	list := feed.List().WithFaces(declarations)
	if len(list.Integrations) != 3 {
		t.Fatalf("groups: %+v", list.Integrations)
	}
	group := list.Integrations[0]
	if group.ID != "chat" || group.Title != "Team chat" || len(group.Members) != 2 || group.Face.Connection != "reauth" || len(group.Face.ConnectionParts) != 2 || group.Face.What != "Server and personal DMs" {
		t.Fatalf("group: %+v", group)
	}
	if len(list.Ingestions) != 7 {
		t.Fatal("grouping removed individual monitor details")
	}
	if len((IngestionList{}).WithFaces(WatcherFile{}).Integrations) != 0 {
		t.Fatal("empty group")
	}
}

func TestMonitorServiceMigrationAndExplicitOverride(t *testing.T) {
	for name, want := range map[string]string{"discord-server-monitor": "discord", "discord-personal-dm": "discord", "google-docs": "google-docs", "browser-keepalive-google": "google-account", "nightly": ""} {
		service, _ := monitorService(Watcher{Name: name})
		if service != want {
			t.Fatalf("%s: %s != %s", name, service, want)
		}
	}
	service, title := monitorService(Watcher{Name: "discord-personal-dm", Service: "work-chat", ServiceTitle: "Work chat"})
	if service != "work-chat" || title != "Work chat" {
		t.Fatal(service, title)
	}
}

func TestIntegrationDescribesCredentialsEventsAndTools(t *testing.T) {
	list := IngestionList{Ingestions: []ingestion.Status{{Name: "discord-personal-dm", Health: "ok"}}, Faces: map[string]WatcherFace{
		"discord-personal-dm": {Service: "discord", ServiceTitle: "Discord", Connection: "connected"},
	}}.groupIntegrations()
	parts := list.Integrations[0].Parts
	if parts.Credentials.State != "connected" || parts.Events.State != "connected" || parts.Tools.State != "connected" {
		t.Fatalf("parts: %+v", parts)
	}
	if len(parts.Tools.Items) != 2 || parts.Tools.Items[0] != "discord web-read" {
		t.Fatalf("tools: %+v", parts.Tools.Items)
	}
	list.Ingestions[0].Health = "down"
	if got := list.groupIntegrations().Integrations[0].Parts.Events.State; got != "error" {
		t.Fatalf("events state: %s", got)
	}
}

func TestIntegrationPartsMergeConservatively(t *testing.T) {
	list := IngestionList{Ingestions: []ingestion.Status{{Name: "one"}, {Name: "two"}}, Faces: map[string]WatcherFace{
		"one": {Service: "chat", ConnectionParts: []ConnectionPart{{Name: "Bot", State: "connected"}}},
		"two": {Service: "chat", ConnectionParts: []ConnectionPart{{Name: "Bot", State: "reauth"}}},
	}}.groupIntegrations()
	parts := list.Integrations[0].Face.ConnectionParts
	if len(parts) != 1 || parts[0].State != "reauth" {
		t.Fatalf("parts: %+v", parts)
	}
}

func TestIntegrationEventsNotApplicableAndLocalTools(t *testing.T) {
	base := IngestionList{Ingestions: []ingestion.Status{{Name: "local-metrics", Health: "ok"}}, Faces: map[string]WatcherFace{
		"local-metrics": {Service: "local-metrics", ServiceTitle: "Local Metrics", Connection: "connected", Events: "not_applicable"},
	}}
	// Without project-local tool declarations, custom services expose no built-in tools.
	withoutLocal := base.groupIntegrations()
	if len(withoutLocal.Integrations) != 1 {
		t.Fatalf("integrations: %+v", withoutLocal.Integrations)
	}
	if parts := withoutLocal.Integrations[0].Parts; parts.Credentials.State != "connected" || parts.Events.State != "not_applicable" || parts.Tools.State != "disconnected" || len(parts.Tools.Items) != 0 {
		t.Fatalf("parts without local tools: %+v", parts)
	}
	// With project-local tool declarations, the project's integration shows its tools.
	withLocal := base.groupIntegrationsWithTools(map[string][]string{
		"local-metrics": {"metrics status", "metrics query"},
	})
	parts := withLocal.Integrations[0].Parts
	if parts.Credentials.State != "connected" || parts.Events.State != "not_applicable" || parts.Tools.State != "connected" {
		t.Fatalf("parts with local tools: %+v", parts)
	}
	if len(parts.Tools.Items) != 2 || parts.Tools.Items[0] != "metrics status" {
		t.Fatalf("tools: %+v", parts.Tools.Items)
	}
}
