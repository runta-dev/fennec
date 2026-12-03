package relayreport

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const samplePrefix = "device relay health sample: "
const maximumSampleGap = time.Minute

type sample struct {
	Schema        int       `json:"schema"`
	Device        string    `json:"device"`
	Started       time.Time `json:"started"`
	Finished      time.Time `json:"finished"`
	Healthy       bool      `json:"healthy"`
	NetworkOnline *bool     `json:"network_online"`
	Reason        string    `json:"reason"`
}

type outage struct {
	Started   time.Time  `json:"first_failed_probe_at"`
	Recovered *time.Time `json:"first_successful_probe_at"`
	Duration  *float64   `json:"observed_duration_seconds"`
	Class     string     `json:"class"`
	Reason    string     `json:"reason"`
	Censored  bool       `json:"censored"`
}

type powerEvent struct {
	At     time.Time
	Asleep bool
}

type report struct {
	Schema          int            `json:"schema"`
	Device          string         `json:"device"`
	Start           time.Time      `json:"window_start"`
	End             time.Time      `json:"window_end"`
	Sources         []string       `json:"sources"`
	Complete        bool           `json:"coverage_complete"`
	Samples         int            `json:"health_samples"`
	Unobserved      float64        `json:"unobserved_seconds"`
	Online          *int           `json:"online_reconnections"`
	ObservedOnline  int            `json:"observed_online_reconnections"`
	ObservedOffline int            `json:"observed_offline_reconnections"`
	ObservedUnknown int            `json:"observed_unknown_reconnections"`
	Reasons         map[string]int `json:"outage_reason_counts"`
	Outages         []outage       `json:"outages"`
	Legacy          map[string]int `json:"legacy_records_not_reconnections"`
	Limitations     []string       `json:"limitations"`
}

func Command(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("mac-relay-report", flag.ContinueOnError)
	mac := flags.String("mac-log", "", "Mac daemon log glob (required)")
	cloud := flags.String("cloud-log", "", "optional device-specific cloud relay log")
	power := flags.String("power-log", "", "optional pmset -g log export")
	device := flags.String("device", "", "paired Mac device ID (required)")
	endFlag := flags.String("end", "", "window end, RFC3339; defaults to now")
	window := flags.Duration("window", 24*time.Hour, "reporting window")
	zone := flags.String("mac-zone", "Asia/Singapore", "timezone of legacy Mac log timestamps")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *mac == "" || *device == "" || *window <= 0 {
		return fmt.Errorf("--mac-log, --device and a positive --window are required")
	}
	location, err := time.LoadLocation(*zone)
	if err != nil {
		return err
	}
	end := time.Now()
	if *endFlag != "" {
		end, err = time.Parse(time.RFC3339, *endFlag)
		if err != nil {
			return err
		}
	}
	result := report{Schema: 1, Device: *device, Start: end.Add(-*window), End: end, Sources: []string{}, Reasons: map[string]int{}, Outages: []outage{}, Legacy: map[string]int{}, Limitations: []string{
		"One reconnection is a failed end-to-end health probe episode followed by a successful probe; concurrent bridge retries are not additional reconnections.",
		"Durations run from failed-probe completion to successful-probe completion, not exact physical disconnect/recovery times. Unobserved gaps and daemon restarts cannot be counted as zero.",
		"Network-online means the Mac network monitor reports an available path; it does not prove Internet reachability. Sleep requires power-log evidence; missing evidence remains unknown.",
		"Legacy failure/retry/start records are diagnostics, not reconnect counts. Planned deployment interruptions are not excluded from the online KR.",
	}}
	paths, err := filepath.Glob(*mac)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return fmt.Errorf("no Mac logs match %q", *mac)
	}
	if *cloud != "" {
		paths = append(paths, *cloud)
	}
	var samples []sample
	seen := map[string]int{}
	for _, path := range paths {
		result.Sources = append(result.Sources, path)
		occurrences := map[string]int{}
		err = scanFile(path, func(line string) error {
			occurrences[line]++
			if occurrences[line] <= seen[line] {
				return nil
			}
			if index := strings.Index(line, samplePrefix); index >= 0 {
				var entry sample
				if err := json.Unmarshal([]byte(line[index+len(samplePrefix):]), &entry); err != nil {
					return fmt.Errorf("invalid health sample: %w", err)
				}
				if entry.Schema != 1 || entry.Finished.IsZero() || entry.Started.IsZero() || entry.Finished.Before(entry.Started) {
					return fmt.Errorf("invalid health sample schema/times")
				}
				if entry.Device == *device && !entry.Finished.After(end) {
					samples = append(samples, entry)
				}
				return nil
			}
			at, ok := logTime(line, location)
			if !ok || at.Before(result.Start) || at.After(end) {
				return nil
			}
			for name, text := range map[string]string{
				"daemon_starts":       "fennec daemon starting:",
				"bridge_failures":     "device relay retry:",
				"probe_failures":      "device relay probe failed",
				"link_ends":           "device relay link ended:",
				"empty_pool_failures": "dropped: no Mac bridge within",
				"handshake_retries":   "mac relay dial retry",
				"exhausted_dials":     "mac relay dial failed:",
				"cloud_relay_starts":  " started: bridge ",
			} {
				if strings.Contains(line, text) {
					result.Legacy[name]++
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		for line, count := range occurrences {
			seen[line] = max(seen[line], count)
		}
	}
	var powerEvents []powerEvent
	if *power != "" {
		result.Sources = append(result.Sources, *power)
		err = scanFile(*power, func(line string) error {
			fields := strings.Fields(line)
			if len(fields) < 5 {
				return nil
			}
			if fields[3] != "Sleep" && fields[3] != "Wake" {
				return nil
			}
			if fields[4] == "Requests" {
				return nil
			}
			at, err := time.Parse("2006-01-02 15:04:05 -0700", strings.Join(fields[:3], " "))
			if err != nil {
				return err
			}
			powerEvents = append(powerEvents, powerEvent{At: at, Asleep: fields[3] == "Sleep"})
			return nil
		})
		if err != nil {
			return err
		}
	}
	analyze(&result, samples, powerEvents)
	if *cloud == "" || result.Legacy["daemon_starts"] > 0 || result.Legacy["cloud_relay_starts"] > 0 || result.Legacy["link_ends"] > 0 || result.Legacy["handshake_retries"] > 0 || result.Legacy["exhausted_dials"] > 0 || result.Legacy["empty_pool_failures"] > 0 {
		result.Complete = false
		result.Online = nil
		result.Limitations = append(result.Limitations, "A missing command log, daemon/relay start, link end or command-path failure prevents a definitive zero; sampled health alone can miss brief interruptions.")
	}
	result.Start, result.End = result.Start.In(location), result.End.In(location)
	for index := range result.Outages {
		entry := &result.Outages[index]
		entry.Started = entry.Started.In(location)
		if entry.Recovered != nil {
			at := entry.Recovered.In(location)
			entry.Recovered = &at
		}
	}
	return json.NewEncoder(output).Encode(result)
}

func analyze(result *report, samples []sample, power []powerEvent) {
	sort.Slice(samples, func(left, right int) bool { return samples[left].Finished.Before(samples[right].Finished) })
	sort.Slice(power, func(left, right int) bool { return power[left].At.Before(power[right].At) })
	var previous *sample
	var active *outage
	covered := time.Duration(0)
	hasGap := false
	uncertain := false
	finish := func(through time.Time) {
		if active != nil {
			if !through.Before(result.Start) {
				result.Outages = append(result.Outages, *active)
				result.Reasons[active.Reason]++
				uncertain = uncertain || active.Censored || active.Class == "unknown"
				if active.Recovered != nil && !active.Censored {
					switch active.Class {
					case "online":
						result.ObservedOnline++
					case "offline":
						result.ObservedOffline++
					default:
						result.ObservedUnknown++
					}
				}
			}
			active = nil
		}
	}
	for index := range samples {
		entry := &samples[index]
		if entry.Finished.After(result.End) {
			break
		}
		if !entry.Finished.Before(result.Start) {
			result.Samples++
		}
		gap := previous != nil && entry.Finished.Sub(previous.Finished) > maximumSampleGap
		if gap && entry.Finished.After(result.Start) {
			hasGap = true
		}
		if gap && active != nil {
			active.Censored = true
			finish(entry.Finished)
		}
		if previous != nil && !gap {
			start := previous.Finished
			if start.Before(result.Start) {
				start = result.Start
			}
			if entry.Finished.After(start) {
				covered += entry.Finished.Sub(start)
			}
		}
		if !entry.Healthy {
			classification := classify(*entry, power)
			if active == nil {
				active = &outage{Started: entry.Finished, Class: classification, Reason: entry.Reason, Censored: previous == nil || gap}
			} else if active.Class != classification {
				active.Class = "unknown"
			}
		} else if active != nil {
			at := entry.Finished
			active.Recovered = &at
			if !active.Censored {
				duration := at.Sub(active.Started).Seconds()
				active.Duration = &duration
			}
			finish(entry.Finished)
		}
		previous = entry
	}
	if active != nil {
		active.Censored = true
		finish(result.End)
	}
	result.Unobserved = max(0, result.End.Sub(result.Start).Seconds()-covered.Seconds())
	result.Complete = result.Samples > 0 && !hasGap && !uncertain && result.Unobserved <= 2*maximumSampleGap.Seconds()
	if result.Complete {
		count := result.ObservedOnline
		result.Online = &count
	}
}

func classify(entry sample, power []powerEvent) string {
	var prior *powerEvent
	for index := range power {
		event := &power[index]
		if event.At.After(entry.Finished) {
			break
		}
		if event.At.After(entry.Started) && prior != nil && prior.Asleep {
			return "offline"
		}
		if event.At.After(entry.Started) && event.Asleep {
			return "offline"
		}
		prior = event
	}
	if prior != nil && prior.Asleep {
		return "offline"
	}
	if entry.NetworkOnline != nil && !*entry.NetworkOnline {
		return "offline"
	}
	if entry.NetworkOnline != nil && *entry.NetworkOnline && prior != nil {
		return "online"
	}
	return "unknown"
}

func scanFile(path string, visit func(string) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(io.LimitReader(file, 256<<20))
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		if err := visit(scanner.Text()); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	if info, err := file.Stat(); err != nil {
		return err
	} else if info.Size() > 256<<20 {
		return fmt.Errorf("%s exceeds read limit; select daily logs", path)
	}
	return scanner.Err()
}

func logTime(line string, location *time.Location) (time.Time, bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return time.Time{}, false
	}
	if at, err := time.Parse(time.RFC3339Nano, fields[0]); err == nil {
		return at, true
	}
	at, err := time.ParseInLocation("2006/01/02 15:04:05.999999999", fields[0]+" "+fields[1], location)
	return at, err == nil
}
