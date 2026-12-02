package cli

import (
	"slices"
	"testing"
)

func TestParseReadyAgents(t *testing.T) {
	raw := []byte(`{"agents":[{"agent":"codex","models":[]},{"agent":"kimi","models":[]}]}`)
	if got := parseReadyAgents(raw); !slices.Equal(got, []string{"codex", "kimi"}) {
		t.Fatal(got)
	}
	if got := parseReadyAgents([]byte(`not json`)); got != nil {
		t.Fatal(got)
	}
}
