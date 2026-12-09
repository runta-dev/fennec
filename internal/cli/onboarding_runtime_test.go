package cli

import "testing"

// FEN-1264: a replacement cloud computer is a new installation. Get started
// and the per-agent cloud confirmations start over; the same computer, or
// the first one an upgraded install records, keeps them.
func TestOnboardingStartsOverOnReplacementCloudComputer(t *testing.T) {
	home := t.TempDir()
	settings := newDesktopSettingsWithMagpie(home, func() bool { return true })
	settings.value.GetStartedDone, settings.value.GetStartedHidden = true, true
	settings.markAgentCloudConfirmed("codex")

	if settings.bindOnboardingRuntime("integration", "first") {
		t.Fatal("the first recorded computer reset an upgraded install")
	}
	if v := settings.snapshot().(desktopPreferences); !v.GetStartedDone || len(v.CloudEnableConfirmedAgents) != 1 {
		t.Fatalf("first bind changed onboarding: %+v", v)
	}
	if settings.bindOnboardingRuntime("integration", "first") {
		t.Fatal("reconnecting to the same computer reset onboarding")
	}
	if settings.bindOnboardingRuntime("production", "other") {
		t.Fatal("another environment's computer reset this one")
	}
	if !settings.bindOnboardingRuntime("integration", "replacement") {
		t.Fatal("replacement computer did not reset onboarding")
	}
	v := newDesktopSettingsWithMagpie(home, func() bool { return true }).snapshot().(desktopPreferences)
	if v.GetStartedDone || v.GetStartedHidden || len(v.CloudEnableConfirmedAgents) != 0 || v.OnboardingRuntimes["integration"] != "replacement" {
		t.Fatalf("replacement kept onboarding state: %+v", v)
	}
}
