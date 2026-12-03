package localssh

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"strings"
	"time"
)

type relayHealthSample struct {
	Schema        int       `json:"schema"`
	Device        string    `json:"device"`
	Started       time.Time `json:"started"`
	Finished      time.Time `json:"finished"`
	Healthy       bool      `json:"healthy"`
	NetworkOnline *bool     `json:"network_online"`
	Reason        string    `json:"reason,omitempty"`
}

func relayFailureReason(err error) string {
	if err == nil {
		return ""
	}
	var timeout net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout(), strings.Contains(err.Error(), "deadline exceeded"):
		return "timeout"
	case errors.Is(err, io.EOF), strings.Contains(err.Error(), "EOF"):
		return "eof"
	case strings.Contains(err.Error(), "signal: killed"):
		return "probe_terminated"
	case strings.Contains(err.Error(), "connection reset"):
		return "reset"
	case strings.Contains(err.Error(), "disconnected"):
		return "transport_disconnected"
	default:
		return "probe_failed"
	}
}

func recordRelayHealth(config LinkConfig, device string, started time.Time, err error) {
	sample := relayHealthSample{Schema: 1, Device: device, Started: started, Finished: time.Now(), Healthy: err == nil, Reason: relayFailureReason(err)}
	if config.Network != nil {
		online := config.Network.Online()
		sample.NetworkOnline = &online
	}
	data, marshalErr := json.Marshal(sample)
	if marshalErr == nil {
		log.Printf("device relay health sample: %s", data)
	}
}
