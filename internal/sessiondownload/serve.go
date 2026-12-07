// Package sessiondownload moves one file out of a cloud session's workspace
// (~/.fen/<session>) to the caller, so artifacts such as a git format-patch
// mbox or a git bundle never travel as reply text and cannot be truncated.
//
// The cloud side (Serve, run as `fennec-terminal session-download`) confines
// the path to the workspace and streams the file on stdout:
//
//	{"fennec_download":1,"path":"<workspace-relative>","bytes":N}\n   header
//	<exactly N raw bytes>
//	{"sha256":"<hex of the bytes sent>","bytes":N}\n                  trailer
//
// A failure writes one {"error":{code,message,exit_code}} line to stderr and
// exits non-zero; a trailer is never written after a failure. The caller
// (Fetch) re-hashes the bytes it receives, compares with the trailer, and only
// then moves the file into place.
package sessiondownload

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"fennec/internal/sessionid"
)

const (
	// Protocol is the wire version carried in the header.
	Protocol = 1
	// DefaultMaxBytes is the size cap when the caller sets none.
	DefaultMaxBytes int64 = 64 << 20
	// HardMaxBytes is the ceiling --max-bytes cannot exceed.
	HardMaxBytes int64 = 512 << 20
	// MaxPathBytes bounds the requested path.
	MaxPathBytes = 4096
	// Subcommand is the fennec-terminal command that serves a download.
	Subcommand = "session-download"

	maxHeaderLine  = 4096
	maxTrailerLine = 1024
)

// Error is a download failure with its machine code and the exit code of the
// `fen session` table (2 invalid input, 4 not found, 5 unavailable, 1 failed).
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Exit    int    `json:"exit_code"`
}

func (e *Error) Error() string { return e.Message }

func invalid(format string, args ...any) *Error {
	return &Error{Code: "invalid_input", Message: fmt.Sprintf(format, args...), Exit: 2}
}
func notFound(format string, args ...any) *Error {
	return &Error{Code: "not_found", Message: fmt.Sprintf(format, args...), Exit: 4}
}
func failed(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...), Exit: 1}
}
func tooLarge(size, limit int64) *Error {
	return &Error{Code: "too_large", Exit: 2, Message: fmt.Sprintf("File is %d bytes, over the %d byte limit; raise --max-bytes (at most %d)", size, limit, HardMaxBytes)}
}

// Header opens the stream.
type Header struct {
	Protocol int    `json:"fennec_download"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
}

// Trailer closes the stream; SHA256 covers exactly the bytes the cloud sent.
type Trailer struct {
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// ValidateMaxBytes returns the effective limit: def when n is 0 and unset.
func ValidateMaxBytes(n int64) *Error {
	if n <= 0 || n > HardMaxBytes {
		return invalid("--max-bytes must be between 1 and %d", HardMaxBytes)
	}
	return nil
}

// ValidatePath is the lexical check both sides apply before touching the
// filesystem: no empty path, control characters, or '..' component.
func ValidatePath(p string) *Error {
	switch {
	case p == "":
		return invalid("Supply a path inside the session workspace")
	case len(p) > MaxPathBytes:
		return invalid("Path is longer than %d bytes", MaxPathBytes)
	case !utf8.ValidString(p) || strings.IndexFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0:
		return invalid("Path must be valid text without control characters")
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return invalid("Path must not contain '..'")
		}
	}
	return nil
}

var workspaceIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

func sessionWorkspaceID(home, session string) string {
	data, err := os.ReadFile(filepath.Join(home, ".local", "fennec", "launches", session+".json"))
	if err != nil {
		return ""
	}
	var launch struct {
		Workspace string `json:"workspace"`
	}
	if json.Unmarshal(data, &launch) == nil && workspaceIDPattern.MatchString(launch.Workspace) {
		return launch.Workspace
	}
	return ""
}

// workspace opens ~/.fen/workspaces/<workspace-id> (for workspace-scoped
// sessions) or ~/.fen/<session> without following a symlink at any step, and
// returns its physical path for containment checks.
func workspace(home, session string) (*os.Root, string, error) {
	if !sessionid.Valid(session) {
		return nil, "", invalid("Invalid session id")
	}
	missing := notFound("Session workspace not found")
	hr, err := os.OpenRoot(home)
	if err != nil {
		return nil, "", failed("failed", "Cannot open the home directory")
	}
	defer hr.Close()
	open := func(parent *os.Root, name string) (*os.Root, error) {
		before, err := parent.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !before.IsDir() {
			return nil, errors.New("not a directory")
		}
		child, err := parent.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		if after, err := child.Stat("."); err != nil || !os.SameFile(before, after) {
			child.Close()
			return nil, errors.New("changed")
		}
		return child, nil
	}
	fenDir, err := open(hr, ".fen")
	if err != nil {
		return nil, "", missing
	}
	defer fenDir.Close()
	if wsID := sessionWorkspaceID(home, session); wsID != "" {
		wsRoot, err := open(fenDir, "workspaces")
		if err == nil {
			defer wsRoot.Close()
			if root, err := open(wsRoot, wsID); err == nil {
				physical, err := filepath.EvalSymlinks(filepath.Join(home, ".fen", "workspaces", wsID))
				if err != nil {
					root.Close()
					return nil, "", missing
				}
				return root, physical, nil
			}
		}
	}
	root, err := open(fenDir, session)
	if err != nil {
		return nil, "", missing
	}
	physical, err := filepath.EvalSymlinks(filepath.Join(home, ".fen", session))
	if err != nil {
		root.Close()
		return nil, "", missing
	}
	return root, physical, nil
}

func local(base, target string) (string, bool) {
	rel, err := filepath.Rel(base, target)
	if err != nil || !filepath.IsLocal(rel) && rel != "." {
		return "", false
	}
	return rel, true
}

// resolve maps the requested path to a workspace-relative path of the real
// file: '..' is rejected, an absolute path must lie inside the workspace, and
// every symlink is resolved and the result re-checked for containment.
func resolve(home, session, physical, requested string) (requestedRel, realRel string, err error) {
	if e := ValidatePath(requested); e != nil {
		return "", "", e
	}
	if strings.HasPrefix(requested, "~/") {
		requested = filepath.Join(home, requested[2:])
	}
	outside := invalid("Path is outside the session workspace")
	if filepath.IsAbs(requested) {
		clean := filepath.Clean(requested)
		var ok bool
		if requestedRel, ok = local(filepath.Join(home, ".fen", session), clean); !ok {
			if requestedRel, ok = local(physical, clean); !ok {
				// Only an alias of the workspace (a symlinked parent) may still
				// resolve inside it. A path that does not exist is "outside":
				// the answer never reveals what exists beyond the workspace.
				resolved, e := filepath.EvalSymlinks(clean)
				if e != nil {
					return "", "", outside
				}
				if requestedRel, ok = local(physical, resolved); !ok {
					return "", "", outside
				}
			}
		}
	} else {
		requestedRel = filepath.Clean(requested)
		if !filepath.IsLocal(requestedRel) {
			return "", "", outside
		}
	}
	if requestedRel == "." {
		return "", "", invalid("Only regular files can be downloaded; this is the workspace directory")
	}
	target, e := filepath.EvalSymlinks(filepath.Join(physical, requestedRel))
	switch {
	case errors.Is(e, fs.ErrNotExist):
		return "", "", notFound("File not found in the session workspace")
	case e != nil && (errors.Is(e, syscall.ELOOP) || strings.Contains(e.Error(), "too many links")):
		return "", "", invalid("Too many symbolic links")
	case e != nil:
		return "", "", failed("failed", "Cannot resolve the path")
	}
	realRel, ok := local(physical, target)
	if !ok {
		return "", "", invalid("Path resolves outside the session workspace through a symbolic link")
	}
	if realRel == "." {
		return "", "", invalid("Only regular files can be downloaded; this is the workspace directory")
	}
	return requestedRel, realRel, nil
}

// Serve streams one regular file of the session workspace to out. It returns
// an *Error for every refusal; nothing but the header may be written before
// the last check that can fail for a reason other than the file changing.
func Serve(ctx context.Context, home, session, requested string, maxBytes int64, out io.Writer) error {
	if e := ValidateMaxBytes(maxBytes); e != nil {
		return e
	}
	root, physical, err := workspace(home, session)
	if err != nil {
		return err
	}
	defer root.Close()
	requestedRel, realRel, err := resolve(home, session, physical, requested)
	if err != nil {
		return err
	}
	return serveRoot(ctx, root, requestedRel, realRel, maxBytes, out)
}

func ServeWorkspace(ctx context.Context, directory, requested string, maxBytes int64, out io.Writer) error {
	if err := ValidateMaxBytes(maxBytes); err != nil {
		return err
	}
	if err := ValidatePath(requested); err != nil {
		return err
	}
	if filepath.IsAbs(requested) {
		return invalid("Workspace-relative path required")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	return serveRoot(ctx, root, requested, requested, maxBytes, out)
}

func serveRoot(ctx context.Context, root *os.Root, requestedRel, realRel string, maxBytes int64, out io.Writer) error {
	// The os.Root open below also refuses to leave the workspace, so a link
	// swapped in after the checks above still cannot escape.
	info, err := root.Stat(realRel)
	if err != nil {
		return openError(err)
	}
	if !info.Mode().IsRegular() {
		return invalid("Only regular files can be downloaded (not a directory, device, socket or pipe)")
	}
	file, err := root.OpenFile(realRel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return openError(err)
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return failed("failed", "Cannot read the file")
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return invalid("Only regular files can be downloaded")
	}
	size := opened.Size()
	if size > maxBytes {
		return tooLarge(size, maxBytes)
	}
	buffered := bufio.NewWriterSize(out, 64<<10)
	header, _ := json.Marshal(Header{Protocol: Protocol, Path: filepath.ToSlash(requestedRel), Bytes: size})
	if _, err = buffered.Write(append(header, '\n')); err != nil {
		return failed("failed", "Cannot write to the stream")
	}
	sum := sha256.New()
	sent, err := io.Copy(io.MultiWriter(buffered, sum), &contextReader{ctx: ctx, r: io.LimitReader(file, size)})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return failed("failed", "Cannot read the file")
	}
	// A file that shrank, grew or was rewritten while streaming no longer
	// matches the header; refuse rather than vouch for a mix of two versions.
	var probe [1]byte
	extra, _ := file.Read(probe[:])
	after, statErr := file.Stat()
	if sent != size || extra > 0 || statErr != nil || after.Size() != size || !after.ModTime().Equal(opened.ModTime()) {
		return failed("file_changed", "File changed while it was being read; retry")
	}
	trailer, _ := json.Marshal(Trailer{SHA256: hex.EncodeToString(sum.Sum(nil)), Bytes: sent})
	if _, err = buffered.Write(append(trailer, '\n')); err != nil {
		return failed("failed", "Cannot write to the stream")
	}
	if err = buffered.Flush(); err != nil {
		return failed("failed", "Cannot write to the stream")
	}
	return nil
}

func openError(err error) *Error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return notFound("File not found in the session workspace")
	case errors.Is(err, fs.ErrPermission):
		return failed("permission_denied", "No permission to read the file")
	}
	// os.Root reports an escape (a link swapped in after the check) this way.
	if strings.Contains(err.Error(), "escapes") {
		return invalid("Path resolves outside the session workspace through a symbolic link")
	}
	return failed("failed", "Cannot open the file")
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// Command is the `fennec-terminal session-download` entry: flags
// --session <id> [--max-bytes N] -- <path>. It returns the process exit code
// and reports a failure as one JSON line on stderr.
func Command(ctx context.Context, home string, args []string, stdout, stderr io.Writer) int {
	var session, requested string
	maxBytes := DefaultMaxBytes
	var failure error
	rest := args
	for len(rest) > 0 && failure == nil {
		switch {
		case rest[0] == "--":
			if len(rest) != 2 {
				failure = invalid("Supply exactly one path")
			} else {
				requested = rest[1]
			}
			rest = nil
		case rest[0] == "--session" && len(rest) >= 2:
			session, rest = rest[1], rest[2:]
		case rest[0] == "--max-bytes" && len(rest) >= 2:
			n, err := strconv.ParseInt(rest[1], 10, 64)
			if err != nil {
				failure = invalid("--max-bytes must be a number")
			}
			maxBytes, rest = n, rest[2:]
		default:
			failure = invalid("Usage: %s --session <id> [--max-bytes N] -- <path>", Subcommand)
		}
	}
	if failure == nil {
		failure = Serve(ctx, home, session, requested, maxBytes, stdout)
	}
	if failure == nil {
		return 0
	}
	var e *Error
	if !errors.As(failure, &e) {
		e = failed("failed", "Download failed")
		if errors.Is(failure, context.Canceled) || errors.Is(failure, context.DeadlineExceeded) {
			e = &Error{Code: "unavailable", Message: "Download was interrupted", Exit: 5}
		}
	}
	line, _ := json.Marshal(map[string]*Error{"error": e})
	fmt.Fprintf(stderr, "%s\n", line)
	return e.Exit
}
