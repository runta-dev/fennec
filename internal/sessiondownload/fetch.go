package sessiondownload

import (
	"bufio"
	"bytes"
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
	"strings"
	"syscall"

	"fennec/internal/commandstream"
)

// Runner runs one command on the cloud computer, copying its stdout and stderr
// to the writers, and returns its outcome (a commandstream.ExitError for a
// non-zero exit).
type Runner func(ctx context.Context, command string, stdout, stderr io.Writer) error

// Options select what is downloaded and where it lands.
type Options struct {
	Session  string
	Path     string // requested path in the session workspace
	MaxBytes int64  // already validated; 0 means DefaultMaxBytes
	Dest     string // final local file path (see ResolveDest)
	Force    bool   // replace an existing Dest
}

// Result is reported as the command's JSON output.
type Result struct {
	Path         string `json:"path"` // workspace-relative path the cloud served
	Bytes        int64  `json:"bytes"`
	SHA256       string `json:"sha256"`        // computed by the client on the received bytes
	RemoteSHA256 string `json:"remote_sha256"` // computed by the session while sending
	Verified     bool   `json:"verified"`
	LocalPath    string `json:"local_path"`
}

var hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ResolveDest decides the local file for a download and refuses to replace an
// existing one without force. Nothing is created.
func ResolveDest(output, remote, cwd string, force bool) (string, error) {
	base := filepath.Base(filepath.Clean(filepath.FromSlash(remote)))
	if base == "." || base == ".." || base == string(filepath.Separator) {
		return "", invalid("Cannot derive a file name from the path; use -o")
	}
	dest := output
	switch {
	case output == "":
		dest = filepath.Join(cwd, base)
	case output == "-":
		return "", invalid("-o - is not supported; stdout carries the JSON result")
	case strings.ContainsRune(output, 0):
		return "", invalid("Invalid output path")
	default:
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(cwd, dest)
		}
		if info, err := os.Stat(dest); err == nil && info.IsDir() {
			dest = filepath.Join(dest, base)
		} else if strings.HasSuffix(output, "/") {
			return "", invalid("Output directory does not exist")
		}
	}
	dest = filepath.Clean(dest)
	if info, err := os.Stat(filepath.Dir(dest)); err != nil || !info.IsDir() {
		return "", invalid("Output directory does not exist")
	}
	if info, err := os.Lstat(dest); err == nil {
		if info.IsDir() {
			return "", invalid("Output path is a directory")
		}
		if !force {
			return "", &Error{Code: "conflict", Exit: 6, Message: "Local file already exists; use --force to replace it"}
		}
	}
	return dest, nil
}

// Fetch downloads one file: the cloud streams it, the client hashes every
// received byte into a temporary file next to Dest, and only a complete
// stream whose hash matches the cloud's is moved into place (atomically; no
// overwrite unless Force). On any failure the partial file is removed.
func Fetch(ctx context.Context, run Runner, o Options) (*Result, error) {
	limit := o.MaxBytes
	if limit == 0 {
		limit = DefaultMaxBytes
	}
	if e := ValidateMaxBytes(limit); e != nil {
		return nil, e
	}
	if e := ValidatePath(o.Path); e != nil {
		return nil, e
	}
	command := fmt.Sprintf(`"$HOME/.local/fennec/bin/fennec-terminal" %s --session %s --max-bytes %d -- %s`, Subcommand, shellQuote(o.Session), limit, shellQuote(o.Path))
	pr, pw := io.Pipe()
	stderr := &boundedBuffer{limit: 16 << 10}
	done := make(chan error, 1)
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	go func() {
		err := run(runCtx, command, pw, stderr)
		pw.Close()
		done <- err
	}()
	received, tmp, receiveErr := receive(ctx, pr, o, limit)
	if receiveErr != nil {
		stopRun() // stop the remote command too
	}
	pr.CloseWithError(io.ErrClosedPipe) // unblock the runner if we stopped early
	runErr := <-done
	remote := remoteError(stderr.Bytes())
	fail := func(err error) (*Result, error) {
		if tmp != "" {
			os.Remove(tmp)
		}
		return nil, err
	}
	switch {
	case remote != nil:
		// The cloud's own reason is authoritative and already coded.
		return fail(remote)
	case ctx.Err() != nil:
		return fail(ctx.Err())
	case receiveErr != nil:
		return fail(receiveErr)
	case runErr != nil:
		if _, ok := commandstream.RemoteExitStatus(runErr); ok {
			return fail(failed("failed", "The cloud computer reported a failed download"))
		}
		if errors.Is(runErr, context.DeadlineExceeded) || errors.Is(runErr, context.Canceled) {
			return fail(runErr)
		}
		return fail(unavailable("Lost the connection to the cloud computer; retry"))
	}
	if err := install(tmp, o.Dest, o.Force); err != nil {
		return fail(err)
	}
	received.LocalPath = o.Dest
	return received, nil
}

func unavailable(message string) *Error {
	return &Error{Code: "unavailable", Message: message, Exit: 5}
}

// remoteError decodes the cloud's last stderr line when it is a coded error.
func remoteError(stderr []byte) *Error {
	lines := bytes.Split(bytes.TrimSpace(stderr), []byte("\n"))
	var wrapper struct {
		Error *Error `json:"error"`
	}
	if json.Unmarshal(lines[len(lines)-1], &wrapper) != nil || wrapper.Error == nil || wrapper.Error.Code == "" || wrapper.Error.Message == "" {
		return nil
	}
	e := wrapper.Error
	switch e.Exit {
	case 1, 2, 4, 5:
	default:
		e.Exit = 1
	}
	return e
}

// receive parses the stream and writes the body to a temporary file in Dest's
// directory. It returns the verified result and the temp path, which the
// caller installs or removes. On failure received is nil; tmp may be set.
func receive(ctx context.Context, in io.Reader, o Options, limit int64) (*Result, string, error) {
	br := bufio.NewReaderSize(in, 64<<10)
	line, err := readLine(br, maxHeaderLine)
	if err != nil {
		return nil, "", unavailable("The cloud computer sent no download; it may be updating or unreachable, retry later")
	}
	var header Header
	if json.Unmarshal(line, &header) != nil || header.Protocol != Protocol || header.Bytes < 0 || header.Path == "" {
		return nil, "", unavailable("The cloud computer does not support session download yet; it may be updating, retry later")
	}
	if header.Bytes > limit {
		return nil, "", tooLarge(header.Bytes, limit)
	}
	file, err := os.CreateTemp(filepath.Dir(o.Dest), "."+filepath.Base(o.Dest)+".download-*")
	if err != nil {
		return nil, "", failed("failed", "Cannot create a temporary file next to the output path")
	}
	tmp := file.Name()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, sum), &contextReader{ctx: ctx, r: io.LimitReader(br, header.Bytes)})
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, tmp, ctx.Err()
		}
		return nil, tmp, failed("failed", "Cannot write the temporary file: %v", underlying(err))
	}
	if n != header.Bytes {
		return nil, tmp, failed("incomplete_transfer", "Transfer ended after %d of %d bytes; nothing was saved", n, header.Bytes)
	}
	line, err = readLine(br, maxTrailerLine)
	if err != nil {
		return nil, tmp, failed("incomplete_transfer", "Transfer ended before the checksum arrived; nothing was saved")
	}
	var trailer Trailer
	if json.Unmarshal(line, &trailer) != nil || !hexDigest.MatchString(trailer.SHA256) || trailer.Bytes != n {
		return nil, tmp, protocol()
	}
	if _, err = br.ReadByte(); err != io.EOF {
		return nil, tmp, protocol()
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	if digest != trailer.SHA256 {
		return nil, tmp, failed("checksum_mismatch", "Checksum mismatch: the cloud computer sent sha256 %s but %s arrived; nothing was saved", trailer.SHA256, digest)
	}
	return &Result{Path: header.Path, Bytes: n, SHA256: digest, RemoteSHA256: trailer.SHA256, Verified: true}, tmp, nil
}

func underlying(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

func protocol() *Error {
	return &Error{Code: "protocol_error", Message: "Unexpected response from the cloud computer", Exit: 1}
}

func readLine(br *bufio.Reader, limit int) ([]byte, error) {
	line, err := br.ReadSlice('\n')
	if err != nil || len(line) > limit {
		if err == nil {
			err = bufio.ErrBufferFull
		}
		return nil, err
	}
	return bytes.TrimRight(line, "\n"), nil
}

// install moves the verified temporary file to dest: link then remove when it
// must not replace anything (link fails if dest exists), rename when forced.
func install(tmp, dest string, force bool) error {
	if err := os.Chmod(tmp, 0o644); err != nil {
		return failed("failed", "Cannot set the file mode")
	}
	conflict := &Error{Code: "conflict", Exit: 6, Message: "Local file already exists; use --force to replace it"}
	if force {
		if info, err := os.Lstat(dest); err == nil && info.IsDir() {
			return invalid("Output path is a directory")
		}
		if err := os.Rename(tmp, dest); err != nil {
			return failed("failed", "Cannot move the file into place: %v", underlying(err))
		}
		syncDir(filepath.Dir(dest))
		return nil
	}
	err := os.Link(tmp, dest)
	switch {
	case err == nil:
		os.Remove(tmp)
	case errors.Is(err, fs.ErrExist):
		return conflict
	case errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.EMLINK):
		// A file system without hard links: fall back to check-then-rename.
		if _, statErr := os.Lstat(dest); statErr == nil {
			return conflict
		}
		if err = os.Rename(tmp, dest); err != nil {
			return failed("failed", "Cannot move the file into place: %v", underlying(err))
		}
	default:
		return failed("failed", "Cannot move the file into place: %v", underlying(err))
	}
	syncDir(filepath.Dir(dest))
	return nil
}

func syncDir(dir string) {
	if f, err := os.Open(dir); err == nil {
		f.Sync()
		f.Close()
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// boundedBuffer keeps the last limit bytes written, so a chatty stderr cannot
// grow without bound but the final error line always survives.
type boundedBuffer struct {
	limit int
	data  []byte
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if len(b.data) > b.limit {
		b.data = append([]byte(nil), b.data[len(b.data)-b.limit:]...)
	}
	return len(p), nil
}
func (b *boundedBuffer) Bytes() []byte { return b.data }
