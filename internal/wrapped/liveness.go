package wrapped

import (
	"time"
)

// Desktop Wrapped waits on progress, not a fixed 120s/330s budget.
// Stall windows and the overall safety cap live here so Go tests and the
// panel share the same numbers.
const (
	// StallNormal is how long the desktop may wait with no heartbeat.
	StallNormal = 60 * time.Second
	// SafetyCap is the hard ceiling for one desktop Wrapped run (said in the code and the report).
	SafetyCap = 15 * time.Minute
)

// Stage names reported on wrapped.status and shown in the loading view.
const (
	StageDetect  = "detect"
	StageCollect = "collect"
	StageRender  = "render"
	StageOpen    = "open"
)

// StageLabel is the plain-words line for the dialog, or "" when unknown.
func StageLabel(stage string) string {
	switch stage {
	case StageDetect:
		return "Looking for your agents…"
	case StageCollect:
		return "Reading your agent history…"
	case StageRender:
		return "Drawing your cards…"
	case StageOpen:
		return "Opening your Year with Agents…"
	}
	return ""
}

// Liveness decides whether a desktop wait should keep going.
// now, started and lastBeat come from the same clock (tests pass a fake).
type Liveness struct{}

// Check returns a fault code when the wait must stop: "timeout" after a stall,
// "safety_cap" after SafetyCap. An empty code means keep waiting.
func (Liveness) Check(now, started, lastBeat time.Time, stage string) (code, message string) {
	if !started.IsZero() && now.Sub(started) >= SafetyCap {
		label := StageLabel(stage)
		if label == "" {
			label = "Generating your Year with Agents…"
		}
		return "safety_cap", "Timed out after 15 minutes while " + trimEllipsis(label)
	}
	beat := lastBeat
	if beat.IsZero() {
		beat = started
	}
	if started.IsZero() {
		return "", ""
	}
	if now.Sub(beat) >= StallNormal {
		label := StageLabel(stage)
		if label == "" {
			label = "Generating your Year with Agents…"
		}
		return "timeout", "Timed out while " + trimEllipsis(label)
	}
	return "", ""
}

func trimEllipsis(s string) string {
	if len(s) >= 3 && s[len(s)-3:] == "…" {
		return s[:len(s)-3]
	}
	return s
}
