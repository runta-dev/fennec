package cli

import (
	"math/rand"
	"reflect"
	"testing"

	"fennec/internal/hookbridge"
	"fennec/internal/launcher"
	"fennec/internal/proptest"
)

// The cloud launch built for a Mac run carries every field of the run's
// intent, including whether it started with no terminal attached.
func TestPropertyBrokerCloudLaunchKeepsBackgroundIntent(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		intent := launcher.LaunchIntent{
			RequestID:  proptest.Word(r, 12),
			Agent:      proptest.Pick(r, "codex", "claude", "pi", "cursor"),
			Directory:  "/" + proptest.Word(r, 10),
			Background: r.Intn(2) == 0,
		}
		for range r.Intn(4) {
			intent.Arguments = append(intent.Arguments, proptest.Text(r, 12))
		}
		for range r.Intn(3) {
			intent.Hooks = append(intent.Hooks, hookbridge.Binding{ID: proptest.Word(r, 8), Name: proptest.Word(r, 6), Event: proptest.Word(r, 6), TimeoutMS: r.Intn(10000)})
		}
		for i := range r.Intn(2) {
			intent.ClaudeSettings = append(intent.ClaudeSettings, hookbridge.ClaudeSettings{Index: i, Data: []byte(`{}`)})
		}
		config := brokerConfiguration{Device: proptest.Word(r, 10)}
		request := launchProjectRequest{Directory: "/" + proptest.Word(r, 10)}
		launch := brokerCloudLaunch(config, request, intent)
		if launch.Background != intent.Background {
			t.Fatalf("background %v became %v", intent.Background, launch.Background)
		}
		if launch.ID != intent.RequestID || launch.Agent != intent.Agent || launch.Device != config.Device || launch.LocalDirectory != request.Directory {
			t.Fatalf("identity lost: %+v from %+v", launch, intent)
		}
		if !reflect.DeepEqual(launch.Arguments, intent.Arguments) || !reflect.DeepEqual(launch.Hooks, intent.Hooks) || !reflect.DeepEqual(launch.ClaudeSettings, intent.ClaudeSettings) {
			t.Fatalf("launch payload lost: %+v from %+v", launch, intent)
		}
	})
}
