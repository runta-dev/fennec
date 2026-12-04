package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fennec/internal/telemetry"
)

var (
	boardThreadsPath  = regexp.MustCompile(`^/v1/projects/[^/]+/requests(/index)?/?$`)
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
