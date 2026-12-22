package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fennec/internal/commandstream"
	"fennec/internal/control"
	"fennec/internal/cpusched"
	"fennec/internal/sessiondownload"
)

const downloadSession = "brave-otter"

// The cloud computer is replaced by an in-process file server.
type downloadFixture struct {
	t         *testing.T
	home      string
	workspace string
	out       string
	transform func([]byte) []byte
	opened    int
}

func newDownloadFixture(t *testing.T) *downloadFixture {
	t.Helper()
	f := &downloadFixture{t: t, home: t.TempDir(), out: t.TempDir()}
	var err error
	f.workspace = filepath.Join(f.home, ".fen", downloadSession)
	if err = os.MkdirAll(f.workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.out)
	old := openSessionDownload
	t.Cleanup(func() { openSessionDownload = old })
	openSessionDownload = func(context.Context, sessionCaller) (sessiondownload.Runner, func(), error) {
		f.opened++
		return func(ctx context.Context, command string, stdout, stderr io.Writer) error {
			fields := strings.Fields(command)
			session, limit := fields[3], fields[5]
			path := strings.ReplaceAll(strings.TrimSuffix(strings.SplitN(command, " -- '", 2)[1], "'"), `'\''`, "'")
			var buffer bytes.Buffer
			code := sessiondownload.Command(ctx, f.home, []string{"--session", strings.Trim(session, "'"), "--max-bytes", limit, "--", path}, &buffer, stderr)
			data := buffer.Bytes()
			if f.transform != nil {
				data = f.transform(data)
			}
			stdout.Write(data)
			if code != 0 {
				return &commandstream.ExitError{Code: code}
			}
			return nil
		}, func() {}, nil
	}
	return f
}

func (f *downloadFixture) write(rel string, data []byte) {
	f.t.Helper()
	path := filepath.Join(f.workspace, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *downloadFixture) download(args ...string) (string, error) {
	f.t.Helper()
	all := append([]string{"download", downloadSession}, args...)
	var output bytes.Buffer
	err := runSessionCommand(all, &output, nil)
	return output.String(), err
}

func downloadFailure(t *testing.T, err error, code string, exit int, json bool) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s/%d, succeeded", code, exit)
	}
	if got := ExitCode(err); got != exit {
		t.Fatalf("exit %d, want %d (%v)", got, exit, err)
	}
	var failure *sessionCommandError
	if !errors.As(err, &failure) || failure.code != code {
		t.Fatalf("code %v, want %s", err, code)
	}
	if json {
		var wrapper struct {
			Error struct {
				Code     string
				Message  string
				ExitCode int `json:"exit_code"`
			}
		}
		if e := jsonUnmarshal(err.Error(), &wrapper); e != nil || wrapper.Error.Code != code || wrapper.Error.ExitCode != exit || wrapper.Error.Message == "" {
			t.Fatalf("not the standard JSON error: %q", err.Error())
		}
	}
}

func jsonUnmarshal(s string, into any) error { return json.Unmarshal([]byte(s), into) }

func digest(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

type downloadResult struct {
	Session      string
	Path         string
	Bytes        int64
	SHA256       string `json:"sha256"`
	RemoteSHA256 string `json:"remote_sha256"`
	Verified     bool
	LocalPath    string `json:"local_path"`
}

func (f *downloadFixture) noLocalFiles() {
	f.t.Helper()
	if entries, _ := os.ReadDir(f.out); len(entries) != 0 {
		f.t.Fatalf("local files left behind: %v", entries)
	}
}

func TestSessionDownloadReportsVerifiedResult(t *testing.T) {
	f := newDownloadFixture(t)
	payload := bytes.Repeat([]byte("From abc Mon Sep 17 00:00:00 2001\n"), 4000)
	f.write("out/0001.mbox", payload)
	for name, args := range map[string][]string{
		"flags after the path": {"out/0001.mbox", "-o", "got.mbox", "--json"},
		"flags before":         {"--json", "-o", "got.mbox", "out/0001.mbox"},
		"after --":             {"-o", "got.mbox", "--json", "--", "out/0001.mbox"},
		"long output":          {"--output", "got.mbox", "out/0001.mbox"},
	} {
		os.Remove(filepath.Join(f.out, "got.mbox"))
		output, err := f.download(args...)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var result downloadResult
		if json.Unmarshal([]byte(output), &result) != nil {
			t.Fatalf("%s: not JSON: %q", name, output)
		}
		local, _ := filepath.Abs("got.mbox")
		if result.Session != downloadSession ||
			result.Path != "out/0001.mbox" || result.Bytes != int64(len(payload)) || result.SHA256 != digest(payload) ||
			result.RemoteSHA256 != result.SHA256 || !result.Verified || result.LocalPath != local {
			t.Fatalf("%s: %+v", name, result)
		}
		got, err := os.ReadFile("got.mbox")
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("%s: content differs: %v", name, err)
		}
	}
	// Without -o the file lands under its own name in the current directory,
	// and the result is JSON even without --json.
	output, err := f.download("out/0001.mbox")
	if err != nil || !strings.Contains(output, `"verified":true`) {
		t.Fatalf("%q %v", output, err)
	}
	if _, err := os.Stat("0001.mbox"); err != nil {
		t.Fatal(err)
	}
	// Absolute workspace paths and an output directory work too.
	os.Mkdir("dir", 0o700)
	if _, err = f.download(filepath.Join(f.workspace, "out/0001.mbox"), "-o", "dir"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join("dir", "0001.mbox")); err != nil {
		t.Fatal(err)
	}
}

func TestSessionDownloadNeverOverwritesWithoutForce(t *testing.T) {
	f := newDownloadFixture(t)
	f.write("a.txt", []byte("new"))
	os.WriteFile("mine", []byte("old"), 0o600)
	_, err := f.download("a.txt", "-o", "mine", "--json")
	downloadFailure(t, err, "conflict", 6, true)
	if data, _ := os.ReadFile("mine"); string(data) != "old" {
		t.Fatalf("overwritten: %q", data)
	}
	if f.opened != 0 {
		t.Fatal("transferred a file it would not be allowed to store")
	}
	if _, err = f.download("a.txt", "-o", "mine", "--force"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile("mine"); string(data) != "new" {
		t.Fatalf("not replaced: %q", data)
	}
}

func TestSessionDownloadRejectsTraversalAndSymlinkEscapes(t *testing.T) {
	f := newDownloadFixture(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600)
	os.WriteFile(filepath.Join(f.home, "secret"), []byte("secret"), 0o600)
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(f.workspace, "link"))
	os.Symlink(outside, filepath.Join(f.workspace, "dirlink"))
	for _, path := range []string{"../secret", "x/../../secret", "a/../b", filepath.Join(f.home, "secret"), "/etc/passwd", "link", "dirlink/secret", filepath.Join(f.workspace, "link")} {
		_, err := f.download(path, "--json")
		downloadFailure(t, err, "invalid_input", 2, true)
		f.noLocalFiles()
	}
	// The lexical checks need no cloud round trip at all.
	f.opened = 0
	_, err := f.download("../secret")
	downloadFailure(t, err, "invalid_input", 2, false)
	if f.opened != 0 {
		t.Fatal("traversal reached the cloud computer")
	}
}

func TestSessionDownloadSizeCap(t *testing.T) {
	f := newDownloadFixture(t)
	f.write("big", bytes.Repeat([]byte("x"), 2048))
	_, err := f.download("big", "--max-bytes", "2047", "--json")
	downloadFailure(t, err, "too_large", 2, true)
	if !strings.Contains(err.Error(), "2048") {
		t.Fatalf("message omits the size: %v", err)
	}
	f.noLocalFiles()
	if _, err = f.download("big", "--max-bytes", "2048"); err != nil {
		t.Fatalf("exactly at the cap: %v", err)
	}
	os.Remove("big")
	for _, limit := range []string{"0", "-5", strconv.FormatInt(sessiondownload.HardMaxBytes+1, 10), "abc"} {
		_, err = f.download("big", "--max-bytes", limit, "--json")
		downloadFailure(t, err, "invalid_input", 2, true)
	}
	if _, err = f.download("big", "--max-bytes", strconv.FormatInt(sessiondownload.HardMaxBytes, 10)); err != nil {
		t.Fatalf("hard ceiling itself: %v", err)
	}
}

func TestSessionDownloadSHAMismatchAndTruncatedStream(t *testing.T) {
	f := newDownloadFixture(t)
	f.write("p.mbox", bytes.Repeat([]byte("patch\n"), 5000))
	f.transform = func(s []byte) []byte {
		i := bytes.LastIndex(bytes.TrimRight(s, "\n"), []byte("\n"))
		return append(append([]byte{}, s[:i+1]...), []byte(`{"sha256":"`+strings.Repeat("0", 64)+`","bytes":30000}`+"\n")...)
	}
	_, err := f.download("p.mbox", "--json")
	downloadFailure(t, err, "checksum_mismatch", 1, true)
	f.noLocalFiles()
	f.transform = func(s []byte) []byte { return s[:len(s)/2] }
	_, err = f.download("p.mbox", "--json")
	downloadFailure(t, err, "incomplete_transfer", 1, true)
	f.noLocalFiles()
	// An existing file is left alone by a failed forced download.
	os.WriteFile("keep", []byte("mine"), 0o600)
	_, err = f.download("p.mbox", "-o", "keep", "--force")
	downloadFailure(t, err, "incomplete_transfer", 1, false)
	if data, _ := os.ReadFile("keep"); string(data) != "mine" {
		t.Fatalf("damaged: %q", data)
	}
	if entries, _ := os.ReadDir(f.out); len(entries) != 1 {
		t.Fatalf("temporary file left behind: %v", entries)
	}
}

// helperDownloadProcess is the cloud computer's fennec-terminal in the
// end-to-end test: the shell runs this test binary under that name.
func TestSessionDownloadHelperProcess(t *testing.T) {
	if os.Getenv("FEN_SESSION_DOWNLOAD_HELPER") != "1" {
		t.Skip("helper process")
	}
	home, _ := os.UserHomeDir()
	args := os.Args
	for i, arg := range args {
		if arg == "--" {
			args = args[i+1:]
			break
		}
	}
	if args[0] == "workload-exec" {
		// The resident wraps every command in the cloud's own entry point.
		fmt.Fprintln(os.Stderr, cpusched.ExecWorkload(args[1:]))
		os.Exit(1)
	}
	os.Exit(sessiondownload.Command(context.Background(), home, args[1:], os.Stdout, os.Stderr))
}

// The whole path: CLI -> daemon control socket -> one-shot stream offer ->
// resident terminal stream -> command stream -> the cloud's fennec-terminal.
func TestSessionDownloadEndToEndThroughTheResidentChannel(t *testing.T) {
	s, ctx, _ := managedTransferFixture(t, 40*time.Second)
	t.Setenv("HOME", s.home)
	t.Setenv("FEN_SESSION_DOWNLOAD_HELPER", "1")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(s.home, ".local/fennec/bin/fennec-terminal")
	if err = os.MkdirAll(filepath.Dir(entry), 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexec " + strconv.Quote(binary) + " -test.run='^TestSessionDownloadHelperProcess$' -- \"$@\"\n"
	if err = os.WriteFile(entry, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(s.home, ".fen", downloadSession)
	os.MkdirAll(filepath.Join(workspace, "out"), 0o700)
	payload := make([]byte, 96<<10+5) // the resident stream is paced; keep the test short
	for i := range payload {
		payload[i] = byte(i * 7)
	}
	os.WriteFile(filepath.Join(workspace, "out", "bundle file.bundle"), payload, 0o600)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o600)
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(workspace, "escape"))
	os.WriteFile(filepath.Join(s.home, "secret"), []byte("s"), 0o600)
	client := control.Client{Socket: filepath.Join(s.home, ".config/fennec/ipc/control.sock")}
	call := func(ctx context.Context, method string, params map[string]any, into any) error {
		return client.Call(ctx, method, params, into)
	}
	t.Chdir(t.TempDir())
	run := func(args ...string) (string, error) {
		var output bytes.Buffer
		err := runSessionCommand(append([]string{"download", "--json", downloadSession}, args...), &output, call)
		return output.String(), err
	}
	output, err := run("out/bundle file.bundle", "-o", "got.bundle")
	if err != nil {
		t.Fatal(err)
	}
	var result downloadResult
	if json.Unmarshal([]byte(output), &result) != nil || result.SHA256 != digest(payload) || result.RemoteSHA256 != result.SHA256 || !result.Verified || result.Bytes != int64(len(payload)) || result.Path != "out/bundle file.bundle" {
		t.Fatalf("result %q", output)
	}
	if got, _ := os.ReadFile("got.bundle"); !bytes.Equal(got, payload) {
		t.Fatal("bytes differ end to end")
	}
	// Refusals made by the cloud side keep their codes across the real stream.
	for _, c := range []struct {
		args []string
		code string
		exit int
	}{
		{[]string{"escape", "-o", "e1"}, "invalid_input", 2},
		{[]string{filepath.Join(s.home, "secret"), "-o", "e2"}, "invalid_input", 2},
		{[]string{"out/missing", "-o", "e3"}, "not_found", 4},
		{[]string{"out", "-o", "e4"}, "invalid_input", 2},
		{[]string{"out/bundle file.bundle", "-o", "e5", "--max-bytes", "1000"}, "too_large", 2},
	} {
		_, err := run(c.args...)
		downloadFailure(t, err, c.code, c.exit, true)
	}
	for _, name := range []string{"e1", "e2", "e3", "e4", "e5"} {
		if _, err := os.Stat(name); err == nil {
			t.Fatalf("%s created by a refused download", name)
		}
	}
	if _, err := s.channel.transport.Ping(ctx); err != nil {
		t.Fatal("download destroyed the resident channel", err)
	}
	// A cloud computer without the subcommand is "updating", exit 5.
	if err = os.WriteFile(entry, []byte("#!/bin/sh\necho 'expected launch or attach' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = run("out/bundle file.bundle", "-o", "old")
	downloadFailure(t, err, "unavailable", 5, true)
	if entries, _ := os.ReadDir("."); len(entries) != 1 {
		t.Fatalf("stray files after failures: %v", entries)
	}
}

func TestSessionDownloadDefaultTimeoutScalesWithTheCap(t *testing.T) {
	if got := downloadTimeoutFor(0); got != 10*time.Minute {
		t.Fatal(got)
	}
	if got := downloadTimeoutFor(sessiondownload.DefaultMaxBytes); got != 10*time.Minute {
		t.Fatal(got)
	}
	if got := downloadTimeoutFor(sessiondownload.HardMaxBytes); got != 4096*time.Second {
		t.Fatal(got)
	}
	if got := downloadTimeoutFor(1 << 20); got != 10*time.Minute {
		t.Fatal(got)
	}
}
