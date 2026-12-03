package runta

import (
	"time"

	"fennec/internal/telemetry"
)

// requestRoutes are the Runta requests telemetry times (operation_finished,
// op request), by the kind of request. Only the kind, status code and
// duration are sent, never the URL, body or answer.
var requestRoutes = map[string]string{
	"api.identity":     "account",
	"api.runtime":      "runtime",
	"api.device_keys":  "computer",
	"api.host_key":     "computer",
	"api.runtime_keys": "computer",
}

func recordRequest(stage string, started time.Time, err error) {
	route, ok := requestRoutes[stage]
	if !ok {
		return
	}
	extra := telemetry.Fields{"route": route}
	if status := telemetry.Status(err); status != 0 {
		extra["status"] = status
	} else if err == nil {
		extra["status"] = 200
	}
	telemetry.Operation("request", started, err, extra)
}
