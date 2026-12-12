package runta

import (
	"context"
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

type backgroundContextKey struct{}

// WithBackground marks the requests made with ctx as background work nobody
// waits for (the resource card's refresh, FEN-1358). They are recorded as
// op background_request instead of request, so a slow network's timeouts do
// not count as failed user requests.
func WithBackground(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundContextKey{}, true)
}

func recordRequest(ctx context.Context, stage string, started time.Time, err error) {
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
	if background, _ := ctx.Value(backgroundContextKey{}).(bool); background {
		telemetry.Operation("background_request", started, err, extra)
		return
	}
	telemetry.Operation("request", started, err, extra)
}
