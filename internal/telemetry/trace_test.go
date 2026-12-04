package telemetry

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCloudTelemetryConsentIdentityAndQueuedOptOut(t *testing.T) {
	receiver := &receiver{}
	server := httptest.NewServer(receiver)
	defer server.Close()
	home := t.TempDir()
	t.Setenv("FENNEC_TELEMETRY", "")
	t.Setenv("DO_NOT_TRACK", "")
	Configure(Options{Home: home, Client: "cloud", Version: "0.5.40", URL: server.URL, Cloud: true})
	t.Cleanup(func() { Configure(Options{}) })
	trace := NewTrace("").StartRun()
	trace.Record("owner_wake", time.Now(), nil)
	Flush(context.Background())
	if len(receiver.take()) != 0 {
		t.Fatal("cloud reported before receiving preferences")
	}
	user := "11111111-2222-4333-8444-555555555555"
	if err := SaveCloudPreferences(home, CloudPreferences{Enabled: true, UserID: user}); err != nil {
		t.Fatal(err)
	}
	trace.Record("owner_run_started", time.Now(), nil)
	Flush(context.Background())
	events := receiver.take()
	if len(events) != 1 || events[0]["user_id"] != user || events[0]["message_id"] != trace.MessageID || events[0]["occurred_at_ms"] == nil {
		t.Fatalf("missing identity/correlation: %#v", events)
	}
	trace.Record("owner_run_finished", time.Now(), nil)
	if err := SaveCloudPreferences(home, CloudPreferences{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	Flush(context.Background())
	if len(receiver.take()) != 0 || InstallID(home) != "" {
		t.Fatal("opt-out did not discard queued events and install ID")
	}
	if err := SaveCloudPreferences(home, CloudPreferences{Enabled: true, UserID: "person@example.test"}); err != nil {
		t.Fatal(err)
	}
	trace.Record("owner_wake", time.Now(), nil)
	Flush(context.Background())
	events = receiver.take()
	if len(events) != 1 || events[0]["user_id"] != nil {
		t.Fatalf("invalid identity sent: %#v", events)
	}
}

func TestCloudOptOutCannotBeOverwrittenByAnotherDevice(t *testing.T) {
	home := t.TempDir()
	first := CloudPreferences{Enabled: false, SourceID: newID()}
	second := CloudPreferences{Enabled: true, SourceID: newID()}
	for _, prefs := range []CloudPreferences{first, second} {
		if err := SaveCloudPreferences(home, prefs); err != nil {
			t.Fatal(err)
		}
	}
	if cloudPreferences(home).Enabled {
		t.Fatal("another device overrode opt-out")
	}
	first.Enabled = true
	if err := SaveCloudPreferences(home, first); err != nil {
		t.Fatal(err)
	}
	if !cloudPreferences(home).Enabled {
		t.Fatal("original device could not opt back in")
	}
}

func TestCloudTelemetrySecondDevicePreservesQueuedGeneration(t *testing.T) {
	home := t.TempDir()
	prefs := CloudPreferences{Enabled: true, UserID: "11111111-2222-4333-8444-555555555555", SourceID: newID()}
	if err := SaveCloudPreferences(home, prefs); err != nil {
		t.Fatal(err)
	}
	generation := cloudPreferences(home).Generation
	prefs.SourceID = newID()
	if err := SaveCloudPreferences(home, prefs); err != nil {
		t.Fatal(err)
	}
	if cloudPreferences(home).Generation != generation {
		t.Fatal("same consent and account from another device invalidated queued events")
	}
	prefs.Enabled = false
	if err := SaveCloudPreferences(home, prefs); err != nil {
		t.Fatal(err)
	}
	prefs.Enabled = true
	if err := SaveCloudPreferences(home, prefs); err != nil {
		t.Fatal(err)
	}
	if cloudPreferences(home).Generation == generation {
		t.Fatal("off then on retained pre-opt-out events")
	}
}

func TestTelemetryPreferenceSourceIsStableDuringConcurrentFirstSend(t *testing.T) {
	Configure(Options{Home: t.TempDir()})
	t.Cleanup(func() { Configure(Options{}) })
	sources := make(chan string, 32)
	for range 32 {
		go func() { sources <- Preferences().SourceID }()
	}
	first := <-sources
	if !validID(first) {
		t.Fatal("missing preference source")
	}
	for range 31 {
		if source := <-sources; source != first {
			t.Fatal("concurrent first sends created multiple opt-out sources")
		}
	}
}

func TestCloudStatusDistinguishesMissingSenderAndOffConsumer(t *testing.T) {
	home := t.TempDir()
	status := CloudStatus(home)
	if status["preferences_received"] != false || status["queue_service"] != nil {
		t.Fatalf("missing sender reported alive: %#v", status)
	}
	Configure(Options{Home: home, Client: "cloud", Cloud: true})
	t.Cleanup(func() { Configure(Options{}) })
	Lifecycle("owner_consumer", time.Now(), nil, Fields{"step": "ready", "in_flight": 1})
	status = CloudStatus(home)
	if status["enabled"] != false || status["owner_consumer"].(Health).InFlight != 1 {
		t.Fatalf("off consumer health missing: %#v", status)
	}
}
