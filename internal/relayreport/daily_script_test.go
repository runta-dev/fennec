package relayreport

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDailyCollectionReportsUnknownOnMissingEvidence(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("cloud collector requires GNU date and timeout")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq unavailable")
	}
	for _, scenario := range []struct {
		name     string
		complete bool
		sshFails bool
		rotated  bool
		count    int
	}{
		{"complete", true, false, false, 0},
		{"reconnected", true, false, false, 2},
		{"gap", false, false, false, 0},
		{"unreachable", true, true, false, 0},
		{"rotated", true, false, true, 0},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, content string) string {
				path := filepath.Join(root, name)
				if err := os.WriteFile(path, []byte(content), 0700); err != nil {
					t.Fatal(err)
				}
				return path
			}
			ssh := "#!/bin/sh\ncat >/dev/null\nprintf 'read-only evidence\\n'\n"
			if scenario.sshFails {
				ssh = "#!/bin/sh\nexit 255\n"
			}
			write("ssh", ssh)
			data, err := json.Marshal(map[string]any{"coverage_complete": scenario.complete, "observed_online_reconnections": scenario.count, "observed_offline_reconnections": 0, "observed_unknown_reconnections": 0, "outages": []any{}, "outage_reason_counts": map[string]int{}})
			if err != nil {
				t.Fatal(err)
			}
			fixture := write("fixture.json", string(data))
			reporter := write("reporter", "#!/bin/sh\ncat \"$FIXTURE\"\n")
			cloud := write("cloud.log", "2019-01-01T00:00:00Z cloud evidence\n")
			if scenario.rotated {
				write("cloud.log", "2020-01-02T00:00:00Z cloud evidence\n")
			}
			command := exec.Command("bash", "../../scripts/mac-relay-daily.sh")
			command.Env = append(os.Environ(), "PATH="+root+":"+os.Getenv("PATH"), "FIXTURE="+fixture,
				"FENNEC_RELAY_REPORTER="+reporter, "FENNEC_RELAY_EVIDENCE="+filepath.Join(root, "evidence"),
				"FENNEC_RELAY_CLOUD_LOG="+cloud, "FENNEC_RELAY_END=2020-01-02T05:00:00+08:00")
			output, err := command.Output()
			if (err != nil) != (scenario.sshFails || scenario.rotated) {
				t.Fatalf("unexpected exit: %v: %s", err, output)
			}
			var result struct {
				Status string `json:"status"`
				Count  *int   `json:"reconnections"`
			}
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatalf("expected one JSON object: %v: %s", err, output)
			}
			known := scenario.complete && !scenario.sshFails && !scenario.rotated
			if known != (result.Count != nil) || known != (result.Status == "known") {
				t.Fatalf("incorrect evidence certainty: %s", output)
			}
			if known && *result.Count != scenario.count {
				t.Fatalf("incorrect count: %s", output)
			}
		})
	}
}
