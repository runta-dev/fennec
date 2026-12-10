package relayreport

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCopiedLogsPreserveSameTimestampRecordMultiplicity(t *testing.T) {
	directory := t.TempDir()
	line := "2026/12/03 12:00:00.123456 device relay retry: phase=bridge_wait error=EOF\n"
	for _, name := range []string{"mac.log", "mac-copy.log"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(line+line), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	if err := Command([]string{"--mac-log", filepath.Join(directory, "mac*.log"), "--device", "device", "--end", "2026-12-04T01:35:00+08:00"}, &output); err != nil {
		t.Fatal(err)
	}
	var result report
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Legacy["bridge_failures"] != 2 {
		t.Fatalf("lost repeated workers or doubled copied logs: %+v", result.Legacy)
	}
}

func TestBetweenProbeTransportEventsPreventFalseZero(t *testing.T) {
	start := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	var samples bytes.Buffer
	for index := range 7 {
		at := start.Add(time.Duration(index) * 10 * time.Second)
		entry, err := json.Marshal(sample{Schema: 1, Device: "device", Started: at, Finished: at, Healthy: true})
		if err != nil {
			t.Fatal(err)
		}
		samples.WriteString(samplePrefix)
		samples.Write(entry)
		samples.WriteByte('\n')
	}
	for _, diagnostic := range []string{"", "device relay link ended: error=EOF retry=100ms", "relay-serve 123 started: bridge 456, agent 789"} {
		t.Run(diagnostic, func(t *testing.T) {
			directory := t.TempDir()
			mac := filepath.Join(directory, "mac.log")
			cloud := filepath.Join(directory, "cloud.log")
			if err := os.WriteFile(mac, samples.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cloud, []byte("2026-12-03T12:00:25Z "+diagnostic+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			if err := Command([]string{"--mac-log", mac, "--cloud-log", cloud, "--device", "device", "--window", "1m", "--end", start.Add(time.Minute).Format(time.RFC3339)}, &output); err != nil {
				t.Fatal(err)
			}
			var result report
			if err := json.Unmarshal(output.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if diagnostic == "" {
				if !result.Complete || result.Online == nil || *result.Online != 0 {
					t.Fatalf("healthy control was not complete: %+v", result)
				}
			} else if result.Complete || result.Online != nil {
				t.Fatalf("transport interruption between healthy probes was hidden: %+v", result)
			}
		})
	}
}

func fixtureReport(start time.Time, duration time.Duration) report {
	return report{Start: start, End: start.Add(duration), Reasons: map[string]int{}, Outages: []outage{}}
}

func TestLegacyOnlyIsUnknownNotZero(t *testing.T) {
	result := fixtureReport(time.Now(), 24*time.Hour)
	analyze(&result, nil, nil)
	if result.Online != nil || result.Complete || result.Unobserved != 86400 {
		t.Fatalf("missing observations fabricated zero: %+v", result)
	}
}

func TestFailureEpisodeCountsOnceAndUsesConfirmedRecovery(t *testing.T) {
	start := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	online := true
	entries := []sample{}
	for index := range 7 {
		at := start.Add(time.Duration(index) * 10 * time.Second)
		entries = append(entries, sample{Started: at.Add(-time.Second), Finished: at, Healthy: index == 0 || index >= 5, NetworkOnline: &online, Reason: "eof"})
	}
	result := fixtureReport(start, time.Minute)
	analyze(&result, entries, []powerEvent{{At: start.Add(-time.Hour)}})
	if result.Online == nil || *result.Online != 1 || len(result.Outages) != 1 || result.Outages[0].Duration == nil || *result.Outages[0].Duration != 40 {
		t.Fatalf("wrong episode accounting: %+v", result)
	}
}

func TestSleepAndMissingPowerEvidenceAreNotOnline(t *testing.T) {
	start := time.Now()
	online := true
	entries := []sample{
		{Started: start, Finished: start, Healthy: true, NetworkOnline: &online},
		{Started: start.Add(time.Second), Finished: start.Add(10 * time.Second), NetworkOnline: &online, Reason: "eof"},
		{Started: start.Add(19 * time.Second), Finished: start.Add(20 * time.Second), Healthy: true, NetworkOnline: &online},
	}
	result := fixtureReport(start, 20*time.Second)
	analyze(&result, entries, []powerEvent{{At: start.Add(time.Second), Asleep: true}, {At: start.Add(15 * time.Second)}})
	if result.ObservedOffline != 1 || result.ObservedOnline != 0 {
		t.Fatalf("sleep misclassified: %+v", result)
	}
	result = fixtureReport(start, 20*time.Second)
	analyze(&result, entries, nil)
	if result.Online != nil || result.ObservedUnknown != 1 {
		t.Fatalf("missing power evidence hidden: %+v", result)
	}
}

func TestGapDoesNotInventRecoveryDurationOrZero(t *testing.T) {
	start := time.Now()
	online := true
	entries := []sample{
		{Started: start, Finished: start, Healthy: true, NetworkOnline: &online},
		{Started: start.Add(time.Second), Finished: start.Add(10 * time.Second), NetworkOnline: &online, Reason: "eof"},
		{Started: start.Add(10 * time.Minute), Finished: start.Add(10 * time.Minute), Healthy: true, NetworkOnline: &online},
	}
	result := fixtureReport(start, 10*time.Minute)
	analyze(&result, entries, []powerEvent{{At: start.Add(-time.Hour)}})
	if result.Online != nil || result.Complete || len(result.Outages) != 1 || result.Outages[0].Duration != nil || !result.Outages[0].Censored {
		t.Fatalf("gap treated as observed recovery: %+v", result)
	}
}

func TestRecoveryAcrossWindowBoundaryIsCounted(t *testing.T) {
	start := time.Now()
	online := true
	entries := []sample{
		{Finished: start.Add(-20 * time.Second), Healthy: true, NetworkOnline: &online},
		{Finished: start.Add(-10 * time.Second), NetworkOnline: &online, Reason: "eof"},
		{Finished: start.Add(10 * time.Second), Healthy: true, NetworkOnline: &online},
	}
	result := fixtureReport(start, 10*time.Second)
	analyze(&result, entries, []powerEvent{{At: start.Add(-time.Hour)}})
	if result.ObservedOnline != 1 {
		t.Fatalf("recovery crossing midnight was lost: %+v", result)
	}
}

func TestUpgradeRestartWindowAttributesOutagesAndRecords(t *testing.T) {
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	online := true
	directory := t.TempDir()
	macPath := filepath.Join(directory, "mac.log")
	cloudPath := filepath.Join(directory, "cloud.log")
	powerPath := filepath.Join(directory, "power.log")

	var mac bytes.Buffer
	writeSample := func(offset time.Duration, healthy bool, reason string) {
		at := start.Add(offset)
		entry, err := json.Marshal(sample{
			Schema:        1,
			Device:        "device",
			Started:       at.Add(-time.Second),
			Finished:      at,
			Healthy:       healthy,
			NetworkOnline: &online,
			Reason:        reason,
		})
		if err != nil {
			t.Fatal(err)
		}
		mac.WriteString(samplePrefix)
		mac.Write(entry)
		mac.WriteByte('\n')
	}

	// Healthy -> planned upgrade restart at +15s..+25s -> failed probe at +30s -> recovers at +40s.
	// Then a separate non-restart failure at +2m10s -> recovers at +2m20s.
	writeSample(0, true, "")
	writeSample(10*time.Second, true, "")
	mac.WriteString("2026-12-04T12:00:15Z fennec daemon stopping: pid=100 build=old version=0.3.1 reason=signal\n")
	mac.WriteString("2026-12-04T12:00:25Z fennec daemon starting: pid=101 build=new version=0.3.2 executable=/Applications/Fennec.app/Contents/MacOS/fen os=darwin/arm64\n")
	writeSample(30*time.Second, false, "eof")
	writeSample(40*time.Second, true, "")
	writeSample(70*time.Second, true, "")
	writeSample(100*time.Second, true, "")
	writeSample(130*time.Second, false, "eof")
	writeSample(140*time.Second, true, "")
	writeSample(150*time.Second, true, "")

	cloud := "" +
		"2026-12-04T12:00:20Z conn 1 dropped: no Mac bridge within 5s (parked 0)\n" +
		"2026-12-04T12:00:35Z mac relay dial retry 2/3: EOF\n" +
		"2026-12-04T12:00:40Z mac relay dial failed: Mac relay is reconnecting\n" +
		"2026-12-04T12:02:12Z conn 2 dropped: no Mac bridge within 5s (parked 0)\n"
	power := "2026-12-04 11:00:00 +0000 Wake Wake from Deep Idle\n"

	if err := os.WriteFile(macPath, mac.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cloudPath, []byte(cloud), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(powerPath, []byte(power), 0600); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	if err := Command([]string{
		"--mac-log", macPath,
		"--cloud-log", cloudPath,
		"--power-log", powerPath,
		"--device", "device",
		"--window", "3m",
		"--end", start.Add(3 * time.Minute).Format(time.RFC3339),
	}, &output); err != nil {
		t.Fatal(err)
	}
	var result report
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Reasons[reasonUpgradeRestart] != 1 || result.Reasons["eof"] != 1 {
		t.Fatalf("unexpected outage_reason_counts: %+v", result.Reasons)
	}
	if len(result.Outages) != 2 || result.Outages[0].Reason != reasonUpgradeRestart || result.Outages[1].Reason != "eof" {
		t.Fatalf("unexpected outages: %+v", result.Outages)
	}
	if result.Legacy["empty_pool_failures"] != 2 || result.UpgradeRestartRecords["empty_pool_failures"] != 1 {
		t.Fatalf("empty_pool_failures total=%d upgrade_restart=%d", result.Legacy["empty_pool_failures"], result.UpgradeRestartRecords["empty_pool_failures"])
	}
	if result.UpgradeRestartRecords["handshake_retries"] != 1 || result.UpgradeRestartRecords["exhausted_dials"] != 1 {
		t.Fatalf("unexpected upgrade_restart_records: %+v", result.UpgradeRestartRecords)
	}
}

func TestUpgradeRestartDrainDistinguishesPreservedAndInterrupted(t *testing.T) {
	dir := t.TempDir()
	macPath := filepath.Join(dir, "mac.log")
	start := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)

	mac := "" +
		"2026-12-04T14:00:10Z fennec daemon stopping: pid=200 build=old1 version=0.3.1 reason=signal\n" +
		"2026-12-04T14:00:12Z device relay drain finished: initial=2 preserved=2 interrupted=0 elapsed_ms=1450 timed_out=false\n" +
		"2026-12-04T14:00:16Z fennec daemon starting: pid=201 build=new1 version=0.3.2 executable=/Applications/Fennec.app/Contents/MacOS/fen os=darwin/arm64\n" +
		"2026-12-04T14:01:10Z fennec daemon stopping: pid=201 build=new1 version=0.3.2 reason=signal\n" +
		"2026-12-04T14:01:55Z device relay drain finished: initial=2 preserved=1 interrupted=1 elapsed_ms=45001 timed_out=true\n" +
		"2026-12-04T14:02:00Z fennec daemon starting: pid=202 build=new2 version=0.3.3 executable=/Applications/Fennec.app/Contents/MacOS/fen os=darwin/arm64\n"

	if err := os.WriteFile(macPath, []byte(mac), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := Command([]string{
		"--mac-log", macPath,
		"--device", "device",
		"--window", "5m",
		"--end", start.Add(5 * time.Minute).Format(time.RFC3339),
	}, &output); err != nil {
		t.Fatal(err)
	}
	var result report
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.UpgradeRestartCommands.Drains != 2 ||
		result.UpgradeRestartCommands.Preserved != 3 ||
		result.UpgradeRestartCommands.Interrupted != 1 ||
		result.UpgradeRestartCommands.Timeouts != 1 {
		t.Fatalf("unexpected upgrade_restart_commands: %+v", result.UpgradeRestartCommands)
	}
	if result.UpgradeRestartRecords["commands_preserved"] != 3 ||
		result.UpgradeRestartRecords["commands_interrupted"] != 1 ||
		result.UpgradeRestartRecords["drain_timeouts"] != 1 {
		t.Fatalf("unexpected upgrade_restart_records: %+v", result.UpgradeRestartRecords)
	}
}

func TestAlwaysAwakePowerLogSpanClassifiesOnlineWithoutSleepEvents(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 9, 10, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	online := true
	var mac bytes.Buffer
	for i, healthy := range []bool{true, false, true} {
		at := start.Add(time.Duration(i*10) * time.Second)
		reason := ""
		if !healthy {
			reason = "timeout"
		}
		data, err := json.Marshal(sample{Schema: 1, Device: "device", Started: at.Add(-time.Second), Finished: at, Healthy: healthy, NetworkOnline: &online, Reason: reason})
		if err != nil {
			t.Fatal(err)
		}
		mac.WriteString(samplePrefix)
		mac.Write(data)
		mac.WriteByte('\n')
	}
	macPath := filepath.Join(dir, "mac.log")
	cloudPath := filepath.Join(dir, "cloud.log")
	powerPath := filepath.Join(dir, "power.log")
	if err := os.WriteFile(macPath, mac.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cloudPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// Retained pmset history spans the outage with zero Sleep/Wake events.
	powerFull := "PM ASL data store: /var/log/powermanagement\n" +
		"2026-12-03 09:39:54 +0800 Assertions          \tPID 1640(Amphetamine) Created PreventUserIdleSystemSleep\n" +
		"2026-12-09 10:05:00 +0800 Assertions          \tPID 1640(Amphetamine) Summary\n"
	if err := os.WriteFile(powerPath, []byte(powerFull), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := Command([]string{
		"--mac-log", macPath,
		"--cloud-log", cloudPath,
		"--power-log", powerPath,
		"--device", "device",
		"--window", "30s",
		"--end", start.Add(25 * time.Second).Format(time.RFC3339),
	}, &output); err != nil {
		t.Fatal(err)
	}
	var result report
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ObservedOnline != 1 || result.ObservedUnknown != 0 || !result.Complete {
		t.Fatalf("always-awake power log span did not classify online: %+v", result)
	}
	// Incomplete power history starting after the outage must remain unknown.
	powerLate := "PM ASL data store: /var/log/powermanagement\n" +
		"2026-12-09 10:01:00 +0800 Assertions          \tPID 1640(Amphetamine) Summary\n"
	if err := os.WriteFile(powerPath, []byte(powerLate), 0600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := Command([]string{
		"--mac-log", macPath,
		"--cloud-log", cloudPath,
		"--power-log", powerPath,
		"--device", "device",
		"--window", "30s",
		"--end", start.Add(25 * time.Second).Format(time.RFC3339),
	}, &output); err != nil {
		t.Fatal(err)
	}
	result = report{}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ObservedOnline != 0 || result.ObservedUnknown != 1 || result.Complete {
		t.Fatalf("late power log span was not kept unknown: %+v", result)
	}
}
