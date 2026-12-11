package telemetry

import "time"

// Onboarding uses the normal sender and account attribution. Only fixed schema
// words belong here; never pass an error message, credential, path or command.
func Onboarding(step, action, agent string, extra Fields) {
	fields := Fields{"step": step, "action": action}
	if agent != "" {
		fields["agent"] = SessionAgent(agent)
	}
	for key, value := range extra {
		fields[key] = value
	}
	RecordFrom("", "onboarding_action", fields)
}

func SessionAgent(agent string) string {
	if agent == "codex-desktop" {
		return "codex"
	}
	switch agent {
	case "claude", "codex", "agy", "pi", "kimi", "cursor", "opencode", "grok", "zcode":
		return agent
	default:
		return "other"
	}
}

// BeginOnboarding times an actual operation, independent of UI acknowledgements.
func BeginOnboarding(step, agent string) func(error) {
	start := time.Now()
	Onboarding(step, "start", agent, nil)
	return func(err error) {
		fields := Fields{"duration_ms": time.Since(start).Milliseconds()}
		action := "success"
		if err != nil {
			action = "failed"
			fields["error"] = ErrorKind(err)
			AddRPCCode(fields, err)
			if fields["error"] == "canceled" {
				action = "cancel"
			}
		}
		Onboarding(step, action, agent, fields)
	}
}

// Reason is a fixed failure category for boundaries without an underlying error.
type Reason string

func (r Reason) Error() string         { return string(r) }
func (r Reason) TelemetryKind() string { return string(r) }
