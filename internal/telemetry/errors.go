package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
)

// ErrorKind reduces err to one of the schema's error values, so no error
// message ever leaves the device. It is "" for nil.
func ErrorKind(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &typeErr) {
		return "decode"
	}
	var classified interface{ TelemetryKind() string }
	if errors.As(err, &classified) {
		switch kind := classified.TelemetryKind(); kind {
		case "quota", "provider", "auth", "billing", "rate_limited", "timeout", "http_4xx", "http_5xx", "not_found", "conflict", "no_model",
			"network", "canceled", "disk", "remote_command", "decode", "unavailable", "invalid":
			return kind
		}
	}
	if status := Status(err); status != 0 {
		return StatusKind(status)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return "disk"
	}
	if errors.Is(err, os.ErrNotExist) {
		return "not_found"
	}
	var opErr *net.OpError
	var dnsErr *net.DNSError
	if errors.As(err, &opErr) || errors.As(err, &dnsErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ENETDOWN) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
		return "network"
	}
	var coded interface{ ExitStatus() int }
	if errors.As(err, &coded) {
		return "remote_command"
	}
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "billing") || strings.Contains(text, "balance"):
		return "billing"
	case strings.Contains(text, "context canceled") || strings.Contains(text, "context cancelled"):
		return "canceled"
	case strings.Contains(text, "timeout") || strings.Contains(text, "timed out") || strings.Contains(text, "deadline exceeded"):
		return "timeout"
	case strings.Contains(text, "without exit status"):
		// ssh.ExitMissingError: the SSH channel closed before the remote
		// command reported how it ended, so the connection was lost; the
		// command itself did not fail (FEN-1034).
		return "network"
	case strings.Contains(text, "exit status") || strings.Contains(text, "exited with status"):
		return "remote_command"
	case strings.Contains(text, "connection") || strings.Contains(text, "disconnected") || strings.Contains(text, "eof") ||
		strings.Contains(text, "network is unreachable") || strings.Contains(text, "network is down") ||
		strings.Contains(text, "no route to host") || strings.Contains(text, "no such host") || strings.Contains(text, "broken pipe"):
		return "network"
	}
	return "unknown"
}

// Status is the HTTP status code carried by err (an error with an
// HTTPStatus method, such as runta.APIError), or 0.
func Status(err error) int {
	var withStatus interface{ HTTPStatus() int }
	if errors.As(err, &withStatus) {
		return withStatus.HTTPStatus()
	}
	return 0
}

// StatusKind is the error value for an HTTP status code.
func StatusKind(status int) string {
	switch {
	case status == 401 || status == 403:
		return "auth"
	case status == 402:
		return "billing"
	case status == 404:
		return "not_found"
	case status == 408 || status == 504:
		return "timeout"
	case status == 409:
		return "conflict"
	case status == 429:
		return "rate_limited"
	case status >= 500:
		return "http_5xx"
	case status >= 400:
		return "http_4xx"
	}
	return "unknown"
}
