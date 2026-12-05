package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/control"
	"fennec/internal/telemetry"
)

var (
	boardThreadsPath  = regexp.MustCompile(`^/v1/projects/[^/]+/requests(/index(/[0-9]+/[^/]+)?|/changes/[0-9]+)?/?$`)
	boardMessagesPath = regexp.MustCompile(`^/v1/projects/[^/]+/main(/bare)?(/last/[0-9]+)?/?$|^/v1/projects/[^/]+/requests/[0-9]+/?$`)
	boardSendPath     = regexp.MustCompile(`^/v1/projects/[^/]+/(main/messages|requests|requests/[0-9]+/messages)/?$`)
)

// boardOperation names the user-facing operation a board request is, for
// telemetry's operation_finished, or "" for requests that are not timed
// (long polls, background sync and everything else).
func boardOperation(method, path string) string {
	path, _, _ = strings.Cut(path, "?")
	switch {
	case method == "POST" && (path == "/v1/projects" || path == "/v1/projects/"):
		return "project_create"
	case method == "GET" && (path == "/v1/projects" || path == "/v1/projects/"):
		return "projects_load"
	case method == "GET" && boardThreadsPath.MatchString(path):
		return "threads_load"
	case method == "GET" && boardMessagesPath.MatchString(path):
		return "messages_load"
	case method == "POST" && boardSendPath.MatchString(path):
		return "message_send"
	}
	return ""
}

// recordBoardOperation sends operation_finished for a timed board request.
// A created project is marked first when it is the first one made on this
// install (a marker file, which holds nothing).
func recordBoardOperation(home, op string, started time.Time, err error) {
	recordBoardOperationResult(home, op, "", nil, started, err)
}

func recordBoardOperationResult(home, op, path string, result json.RawMessage, started time.Time, err error) {
	extra := telemetry.Fields{}
	if op == "message_send" {
		switch {
		case strings.Contains(path, "/main/messages"):
			extra["message_kind"] = "channel"
		case strings.HasSuffix(strings.TrimSuffix(path, "/"), "/requests"):
			extra["message_kind"] = "request"
		default:
			extra["message_kind"] = "followup"
		}
		var message struct {
			Trace telemetry.Trace `json:"trace"`
		}
		if json.Unmarshal(result, &message) == nil {
			for key, value := range message.Trace.Fields() {
				extra[key] = value
			}
		}
	}
	if status := telemetry.Status(err); status != 0 {
		extra["status"] = status
	}
	// An answer that is not JSON fails in every client that reads it.
	if err == nil && result != nil && !json.Valid(result) {
		err = errBoardDecode
	}
	if err != nil {
		err = boardFailure{kind: boardErrorKind(err)}
	}
	if op == "project_create" && err == nil {
		marker := filepath.Join(home, ".config/fennec/telemetry-project-created")
		_, statErr := os.Stat(marker)
		extra["first"] = os.IsNotExist(statErr)
		if os.IsNotExist(statErr) {
			_ = os.WriteFile(marker, nil, 0o600)
		}
	}
	telemetry.Operation(op, started, err, extra)
}

var errBoardDecode = errors.New("board answer is not JSON")

// boardFailure carries the kind boardErrorKind chose to telemetry.Operation,
// so it is sent as is.
type boardFailure struct{ kind string }

func (f boardFailure) Error() string         { return f.kind }
func (f boardFailure) TelemetryKind() string { return f.kind }

// boardErrorKind is the schema error value for a failed board request
// (FEN-1028). The board client turns HTTP answers and connection failures
// into control faults, which carry no status; their codes say what happened.
// A connection failure is classified by its cause (timeout, network,
// canceled), or unavailable when the cloud computer could not be reached
// for another reason.
func boardErrorKind(err error) string {
	if errors.Is(err, errBoardDecode) {
		return "decode"
	}
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &typeErr) {
		return "decode"
	}
	var fault *control.Fault
	if errors.As(err, &fault) {
		switch fault.Code {
		case "not_found":
			return "not_found"
		case "conflict", board.KeyTaken, "board_changed":
			return "conflict"
		case board.ModelRefused:
			return "http_4xx"
		case "invalid_params":
			if fault.Message == "Invalid board request" {
				return "invalid"
			}
			return "http_4xx"
		case "board_failed":
			return "http_5xx"
		case "timeout":
			return "timeout"
		case "canceled":
			return "canceled"
		case "login_required":
			return "auth"
		case "not_ready", "unavailable":
			if kind := telemetry.ErrorKind(fault.Cause); kind == "timeout" || kind == "canceled" || kind == "network" || kind == "decode" {
				return kind
			}
			if kind := telemetry.ErrorKind(fault); kind == "timeout" || kind == "canceled" || kind == "network" || kind == "decode" {
				return kind
			}
			return "unavailable"
		}
	}
	switch {
	case errors.Is(err, board.ErrNotFound):
		return "not_found"
	case errors.Is(err, board.ErrConflict):
		return "conflict"
	case errors.Is(err, board.ErrInvalid):
		return "invalid"
	}
	return telemetry.ErrorKind(err)
}
