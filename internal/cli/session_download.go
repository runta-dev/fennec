package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"fennec/internal/commandstream"
	"fennec/internal/control"
	"fennec/internal/sessiondownload"
	"fennec/internal/sessionid"
)

// downloadTimeoutFor is the default timeout of `session download`: the resident
// socket stream is paced (a few hundred KiB/s at best), so the 60 s of the board
// commands is too short. It allows at least 10 minutes, and 1 s per 128 KiB of
// the size cap, which is 10 minutes for the default 64 MiB cap.
func downloadTimeoutFor(maxBytes int64) time.Duration {
	if maxBytes <= 0 || maxBytes > sessiondownload.HardMaxBytes {
		maxBytes = sessiondownload.DefaultMaxBytes
	}
	return max(10*time.Minute, time.Duration(maxBytes/(128<<10))*time.Second)
}

// openSessionDownload returns a runner for commands on the cloud computer over
// the daemon's resident channel. Tests replace it.
var openSessionDownload = func(ctx context.Context, call sessionCaller) (sessiondownload.Runner, func(), error) {
	var offer transferOffer
	if err := call(ctx, "sessions.download.open", map[string]any{}, &offer); err != nil {
		return nil, nil, err
	}
	// Only the private daemon directory can supply this one-shot endpoint.
	socket, err := controlSocket()
	if err != nil {
		return nil, nil, err
	}
	if filepath.Dir(offer.Socket) != filepath.Dir(socket) {
		return nil, nil, fmt.Errorf("invalid download socket")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", offer.Socket)
	if err != nil {
		return nil, nil, err
	}
	stream := commandstream.NewStream(ctx, conn)
	run := func(ctx context.Context, command string, stdout, stderr io.Writer) error {
		stream.Stdout, stream.Stderr = stdout, stderr
		stop := context.AfterFunc(ctx, func() { stream.Close() })
		defer stop()
		return stream.Run(command)
	}
	return run, func() { stream.Close() }, nil
}

type sessionDownloadRequest struct {
	session  string
	path     string
	output   string
	maxBytes int64 // 0: default
	force    bool
}

// downloadError turns a download failure into the session command's error.
func downloadError(err error) error {
	var failure *sessiondownload.Error
	if errors.As(err, &failure) {
		return &sessionCommandError{code: failure.Code, message: failure.Message, exit: failure.Exit}
	}
	return err
}

func runSessionDownload(ctx context.Context, call sessionCaller, r sessionDownloadRequest, output io.Writer) error {
	limit := r.maxBytes
	if limit == 0 {
		limit = sessiondownload.DefaultMaxBytes
	}
	if e := sessiondownload.ValidateMaxBytes(limit); e != nil {
		return downloadError(e)
	}
	if e := sessiondownload.ValidatePath(r.path); e != nil {
		return downloadError(e)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return &sessionCommandError{code: "invalid_input", message: "Cannot determine the current directory; use an absolute -o", exit: 2}
	}
	dest, err := sessiondownload.ResolveDest(r.output, r.path, cwd, r.force)
	if err != nil {
		return downloadError(err)
	}
	session := r.session
	if !sessionid.Valid(session) {
		return &sessionCommandError{code: "operation_failed", message: "Session operation failed; inspect status before retrying", exit: 1}
	}
	run, closeStream, err := openSessionDownload(ctx, call)
	if err != nil {
		return err
	}
	defer closeStream()
	result, err := sessiondownload.Fetch(ctx, run, sessiondownload.Options{Session: session, Path: r.path, MaxBytes: limit, Dest: dest, Force: r.force})
	if err != nil {
		return downloadError(err)
	}
	return json.NewEncoder(output).Encode(map[string]any{
		"session":       session,
		"path":          result.Path,
		"bytes":         result.Bytes,
		"sha256":        result.SHA256,
		"remote_sha256": result.RemoteSHA256,
		"verified":      result.Verified,
		"local_path":    result.LocalPath,
	})
}

// openDownload offers one resident command stream for a download. Unlike
// transfer.open it takes no scope from the caller: the account and cloud
// computer are the daemon's own.
func (s *daemonServices) openDownload(ctx context.Context, _ json.RawMessage) (any, error) {
	s.mu.Lock()
	owner, runtimeID, connected := s.user, s.config.RuntimeID, s.channel != nil
	s.mu.Unlock()
	if owner == "" {
		return nil, &control.Fault{Code: "login_required", Message: "Sign in to Fennec"}
	}
	if runtimeID == "" || !connected {
		return nil, &control.Fault{Code: "not_ready", Message: "Connecting to the cloud computer", Retryable: true}
	}
	scope, _ := json.Marshal(transferScope{Owner: owner, RuntimeID: runtimeID})
	offer, err := s.openTransfer(ctx, scope)
	if err != nil {
		return nil, &control.Fault{Code: "not_ready", Message: "The cloud computer is not reachable yet", Retryable: true, Cause: err}
	}
	return offer, nil
}
