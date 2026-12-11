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
		name      string
		complete  bool
		sshFails  bool
		truncated bool
		rotated   bool
		count     int
		wantError string
	}{
		{"complete", true, false, false, false, 0, ""},
		{"reconnected", true, false, false, false, 2, ""},
		{"gap", false, false, false, false, 0, ""},
		{"unreachable", true, true, false, false, 0, "mac_collection_failed"},
		{"truncated", true, false, true, false, 0, "mac_collection_corrupt"},
		{"rotated", true, false, false, true, 0, "cloud_history_incomplete"},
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
			ssh := "#!/bin/sh\ncat >/dev/null\nprintf 'read-only evidence\\n' | gzip -c\n"
			if scenario.sshFails {
				ssh = "#!/bin/sh\nexit 255\n"
			} else if scenario.truncated {
				ssh = "#!/bin/sh\ncat >/dev/null\nprintf 'read-only evidence\\n' | gzip -c | head -c 10\n"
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
			wantFail := scenario.sshFails || scenario.truncated || scenario.rotated
			if (err != nil) != wantFail {
				t.Fatalf("unexpected exit: %v: %s", err, output)
			}
			var result struct {
				Status string `json:"status"`
				Count  *int   `json:"reconnections"`
				Error  string `json:"error"`
			}
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatalf("expected one JSON object: %v: %s", err, output)
			}
			known := scenario.complete && !wantFail
			if known != (result.Count != nil) || known != (result.Status == "known") {
				t.Fatalf("incorrect evidence certainty: %s", output)
			}
			if scenario.wantError != "" && result.Error != scenario.wantError {
				t.Fatalf("error=%q, want %q: %s", result.Error, scenario.wantError, output)
			}
			if known && *result.Count != scenario.count {
				t.Fatalf("incorrect count: %s", output)
			}
		})
	}
}

func TestDailyCollectionExtractsWindowAndReadsRotatedBackup(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("cloud collector requires GNU date and timeout")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq unavailable")
	}
	root := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("ssh", "#!/bin/sh\ncat >/dev/null\nprintf 'read-only evidence\\n' | gzip -c\n")
	data, err := json.Marshal(map[string]any{"coverage_complete": true, "observed_online_reconnections": 0, "observed_offline_reconnections": 0, "observed_unknown_reconnections": 0, "outages": []any{}, "outage_reason_counts": map[string]int{}})
	if err != nil {
		t.Fatal(err)
	}
	fixture := write("fixture.json", string(data))
	reporter := write("reporter", "#!/bin/sh\ncat \"$FIXTURE\"\n")
	// end = 2020-01-02T05:00:00+08:00 == 2020-01-01T21:00:00Z
	// 24h window: 2019-12-31T21:00:00Z .. 2020-01-01T21:00:00Z
	write("cloud.log.1", "2019-12-30T00:00:00Z ancient storm line\n2019-12-31T22:00:00Z rotated in-window line\n")
	cloud := write("cloud.log", "2020-01-01T12:00:00Z current in-window line\n2020-01-02T00:00:00Z future line\n")

	command := exec.Command("bash", "../../scripts/mac-relay-daily.sh")
	command.Env = append(os.Environ(), "PATH="+root+":"+os.Getenv("PATH"), "FIXTURE="+fixture,
		"FENNEC_RELAY_REPORTER="+reporter, "FENNEC_RELAY_EVIDENCE="+filepath.Join(root, "evidence"),
		"FENNEC_RELAY_CLOUD_LOG="+cloud, "FENNEC_RELAY_END=2020-01-02T05:00:00+08:00")
	output, err := command.Output()
	if err != nil {
		t.Fatalf("unexpected exit: %v: %s", err, output)
	}
	var result struct {
		Status   string `json:"status"`
		Evidence string `json:"evidence"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatalf("invalid json: %v: %s", err, output)
	}
	if result.Status != "known" {
		t.Fatalf("status=%q, want known: %s", result.Status, output)
	}
	copied, err := os.ReadFile(filepath.Join(result.Evidence, "cloud.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(copied)
	if contains(text, "ancient storm line") || contains(text, "future line") {
		t.Fatalf("expected only window lines, got:\n%s", text)
	}
	if !contains(text, "rotated in-window line") || !contains(text, "current in-window line") {
		t.Fatalf("expected both rotated and current in-window lines, got:\n%s", text)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
