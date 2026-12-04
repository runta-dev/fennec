package wrapped

import (
	"strconv"
	"time"
)

// Desktop Wrapped waits on progress, not a fixed 120s/330s budget.
// Stall windows and the overall safety cap live here so Go tests and the
// panel share the same numbers.
const (
	// StallNormal is how long the desktop may wait with no heartbeat outside ask.
	StallNormal = 60 * time.Second
	// StallAsk is how long one agent model call may stay quiet before the desktop times out.
	StallAsk = 180 * time.Second
	// SafetyCap is the hard ceiling for one desktop Wrapped run (said in the code and the report).
	SafetyCap = 15 * time.Minute
)

// Stage names reported on wrapped.status and shown in the loading view.
const (
	StageDetect  = "detect"
	StageCollect = "collect"
	StageAsk     = "ask"
	StageRender  = "render"
	StageOpen    = "open"
)

// StageLabel is the plain-words line for the dialog, or "" when unknown.
func StageLabel(stage string, askIndex, askTotal int) string {
	switch stage {
	case StageDetect:
		return "Looking for your agents…"
	case StageCollect:
		return "Reading your agent history…"
	case StageAsk:
		if askTotal > 0 && askIndex > 0 {
			return "Asking your agents for notes (" + strconv.Itoa(askIndex) + "/" + strconv.Itoa(askTotal) + ")…"
		}
		return "Asking your agents for notes…"
	case StageRender:
		return "Drawing your cards…"
	case StageOpen:
		return "Opening your Year with Agents…"
	}
	return ""
}

// StallWindow is the quiet period allowed for stage before a desktop timeout.
func StallWindow(stage string) time.Duration {
	if stage == StageAsk {
		return StallAsk
	}
	return StallNormal
}

// Liveness decides whether a desktop wait should keep going.
// now, started and lastBeat come from the same clock (tests pass a fake).
type Liveness struct{}

// Check returns a fault code when the wait must stop: "timeout" after a stall,
// "safety_cap" after SafetyCap. An empty code means keep waiting.
func (Liveness) Check(now, started, lastBeat time.Time, stage string) (code, message string) {
	if !started.IsZero() && now.Sub(started) >= SafetyCap {
		label := StageLabel(stage, 0, 0)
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
	wait := StallWindow(stage)
	if now.Sub(beat) >= wait {
		label := StageLabel(stage, 0, 0)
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
