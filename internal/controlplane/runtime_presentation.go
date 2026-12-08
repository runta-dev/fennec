package controlplane

import "fennec/internal/setup"

func runtimePreparation(state RuntimeState) map[string]string {
	result := make(map[string]string)
	for key, value := range state.Events["runtime_progress"] {
		result[key] = value
	}
	result["runtime_id"] = state.RuntimeID
	switch state.Stage {
	case "disabled", "offline":
		return map[string]string{"stage": state.Stage}
	case "failed":
		result["stage"] = "failed"
		if state.Error == "billing_restricted" {
			result["status"] = "billing_restricted"
		} else if result["status"] != "billing_restricted" && result["status"] != setup.HerdrUpdateRequiredStatus {
			result["status"] = "runtime_preparation_failed"
			if state.Retrying {
				result["stage"] = "setup_retrying"
			}
		}
	case "ready":
		if result["stage"] == "failed" || result["stage"] == "unreachable" || result["stage"] == "offline" || result["stage"] == "" {
			result["stage"] = "agents_installed"
			delete(result, "status")
		}
	case "preparing", "retrying":
		if result["stage"] == "" {
			result["stage"] = "connecting"
		}
	}
	if state.Stage == "failed" && state.Error == setup.HerdrUpdateRequiredStatus {
		result["stage"], result["status"] = "failed", setup.HerdrUpdateRequiredStatus
		return result
	}
	if state.Connection == "unreachable" || state.Stage == "unreachable" {
		result["stage"], result["status"] = "unreachable", "cloud_unreachable"
		if state.Error == "billing_restricted" {
			result["status"] = "billing_restricted"
		}
	} else if state.Connection == "session_unavailable" {
		result["stage"], result["status"] = "session_unavailable", "session_unavailable"
	}
	return result
}
