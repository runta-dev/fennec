package sessiondownload

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"fennec/internal/commandstream"
)

const session = "quiet-meadow"

// The shell-quoting test runs the real command line through sh, re-executing
// this test binary as `fennec-terminal`.
func TestMain(m *testing.M) {
	if os.Getenv("SESSIONDOWNLOAD_HELPER") == "1" {
		home, _ := os.UserHomeDir()
		os.Exit(Command(context.Background(), home, os.Args[2:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

type fixture struct {
	t          *testing.T
	home       string
	sessionDir string
	out        string // local download directory
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	f := &fixture{t: t, home: home, sessionDir: filepath.Join(home, ".fen", session), out: t.TempDir()}
	if err := os.MkdirAll(f.sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) write(rel string, data []byte) string {
	f.t.Helper()
	path := filepath.Join(f.sessionDir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

var commandLine = regexp.MustCompile(`^"\$HOME/\.local/fennec/bin/fennec-terminal" session-download --session '([^']*)' --max-bytes (\d+) -- '(.*)'$`)

// runner serves requests in-process, through the same command-line the client
// builds. transform may rewrite the whole stdout stream (fault injection).
func (f *fixture) runner(transform func([]byte) []byte) Runner {
	return func(ctx context.Context, command string, stdout, stderr io.Writer) error {
		m := commandLine.FindStringSubmatch(command)
		if m == nil {
			f.t.Fatalf("unexpected command line %q", command)
		}
		path := strings.ReplaceAll(m[3], `'\''`, "'")
		var buffer bytes.Buffer
		code := Command(ctx, f.home, []string{"--session", m[1], "--max-bytes", m[2], "--", path}, &buffer, stderr)
		data := buffer.Bytes()
		if transform != nil {
			data = transform(data)
		}
		stdout.Write(data)
		if code != 0 {
			return &commandstream.ExitError{Code: code}
		}
		return nil
	}
}

func (f *fixture) fetch(path string, transform func([]byte) []byte, mutate ...func(*Options)) (*Result, error) {
	f.t.Helper()
	o := Options{Session: session, Path: path, Dest: filepath.Join(f.out, "result.bin")}
	for _, m := range mutate {
		m(&o)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return Fetch(ctx, f.runner(transform), o)
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

func wantError(t *testing.T, err error, code string, exit int) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("want *Error %s/%d, got %v", code, exit, err)
	}
	if e.Code != code || e.Exit != exit {
		t.Fatalf("want %s/%d, got %s/%d: %s", code, exit, e.Code, e.Exit, e.Message)
	}
}

func (f *fixture) noLocalFiles() {
	f.t.Helper()
	entries, _ := os.ReadDir(f.out)
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		f.t.Fatalf("local files left behind: %v", names)
	}
}

func TestDownloadsFileWithMatchingChecksums(t *testing.T) {
	f := newFixture(t)
	payload := make([]byte, 3<<20+17)
	rand.New(rand.NewSource(1)).Read(payload)
	f.write("out/0001.mbox", payload)
	got, err := f.fetch("out/0001.mbox", nil)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(f.out, "result.bin")
	if got.Path != "out/0001.mbox" || got.Bytes != int64(len(payload)) || got.SHA256 != sum(payload) || got.RemoteSHA256 != got.SHA256 || !got.Verified || got.LocalPath != dest {
		t.Fatalf("result %+v", got)
	}
	data, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatal("downloaded bytes differ", err)
	}
	if info, _ := os.Stat(dest); info.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", info.Mode())
	}
	entries, _ := os.ReadDir(f.out)
	if len(entries) != 1 {
		t.Fatalf("temporary file left behind: %v", entries)
	}
}

func TestDownloadsEmptyFile(t *testing.T) {
	f := newFixture(t)
	f.write("empty", nil)
	got, err := f.fetch("empty", nil)
	if err != nil || got.Bytes != 0 || got.SHA256 != sum(nil) || !got.Verified {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestAcceptsSessionPathForms(t *testing.T) {
	f := newFixture(t)
	f.write("dir/file.txt", []byte("hello"))
	if err := os.Symlink("dir/file.txt", filepath.Join(f.sessionDir, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"dir/file.txt",
		"./dir//file.txt",
		filepath.Join(f.sessionDir, "dir/file.txt"),
		"~/.fen/" + session + "/dir/file.txt",
		"alias", // a symlink that stays inside the session directory
	} {
		os.Remove(filepath.Join(f.out, "result.bin"))
		got, err := f.fetch(path, nil)
		if err != nil || got.SHA256 != sum([]byte("hello")) {
			t.Fatalf("%q: %+v %v", path, got, err)
		}
	}
}

func TestRejectsTraversalAndOutsidePaths(t *testing.T) {
	f := newFixture(t)
	secret := filepath.Join(f.home, "secret.txt")
	os.WriteFile(secret, []byte("secret"), 0o600)
	other := filepath.Join(f.home, ".fen", "other-session")
	os.MkdirAll(other, 0o700)
	os.WriteFile(filepath.Join(other, "x"), []byte("x"), 0o600)
	f.write("inside", []byte("ok"))
	for _, path := range []string{
		"../secret.txt",
		"dir/../../secret.txt",
		"a/../inside", // '..' is refused even when it stays inside
		"..",
		secret,
		"/etc/passwd",
		"/nonexistent/anywhere",
		filepath.Join(other, "x"),
		"~/secret.txt",
		f.sessionDir + "/../secret.txt",
		"",
		"bad\x00name",
		"bad\nname",
		strings.Repeat("a", MaxPathBytes+1),
	} {
		_, err := f.fetch(path, nil)
		wantError(t, err, "invalid_input", 2)
		f.noLocalFiles()
	}
	// The error never says whether a path outside the session directory exists.
	_, a := f.fetch(secret, nil)
	_, b := f.fetch(filepath.Join(f.home, "missing.txt"), nil)
	if a.Error() != b.Error() {
		t.Fatalf("outside paths distinguishable: %q vs %q", a, b)
	}
}

func TestRejectsSymlinkEscapes(t *testing.T) {
	f := newFixture(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600)
	os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(f.sessionDir, "abs-link"))
	os.Symlink(filepath.Join("..", "..", "..", "..", "..", "..", outside, "secret.txt"), filepath.Join(f.sessionDir, "rel-link"))
	os.Symlink(outside, filepath.Join(f.sessionDir, "dir-link"))
	os.MkdirAll(filepath.Join(f.sessionDir, "sub"), 0o700)
	os.Symlink(outside, filepath.Join(f.sessionDir, "sub", "nested-link"))
	os.Symlink("loop-b", filepath.Join(f.sessionDir, "loop-a"))
	os.Symlink("loop-a", filepath.Join(f.sessionDir, "loop-b"))
	for _, path := range []string{"abs-link", "rel-link", "dir-link/secret.txt", "sub/nested-link/secret.txt", filepath.Join(f.sessionDir, "abs-link"), "loop-a"} {
		_, err := f.fetch(path, nil)
		wantError(t, err, "invalid_input", 2)
		f.noLocalFiles()
	}
	// A dangling link inside the session directory is just not found.
	os.Symlink("nothing-here", filepath.Join(f.sessionDir, "dangling"))
	_, err := f.fetch("dangling", nil)
	wantError(t, err, "not_found", 4)
	// A session directory that is itself a symlink is refused.
	os.RemoveAll(f.sessionDir)
	os.Symlink(outside, f.sessionDir)
	_, err = f.fetch("secret.txt", nil)
	wantError(t, err, "not_found", 4)
}

func TestOnlyRegularFiles(t *testing.T) {
	f := newFixture(t)
	os.MkdirAll(filepath.Join(f.sessionDir, "folder"), 0o700)
	if err := syscall.Mkfifo(filepath.Join(f.sessionDir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"folder", ".", "pipe", f.sessionDir} {
		_, err := f.fetch(path, nil)
		wantError(t, err, "invalid_input", 2)
		f.noLocalFiles()
	}
}

func TestNotFoundAndBadSession(t *testing.T) {
	f := newFixture(t)
	_, err := f.fetch("missing", nil)
	wantError(t, err, "not_found", 4)
	_, err = f.fetch("x", nil, func(o *Options) { o.Session = "ghost-room" })
	wantError(t, err, "not_found", 4)
	for _, id := range []string{"../etc", "UPPER-case", "a", ""} {
		_, err = f.fetch("x", nil, func(o *Options) { o.Session = id })
		var e *Error
		if !errors.As(err, &e) || e.Exit == 0 {
			t.Fatalf("session %q accepted: %v", id, err)
		}
	}
	f.noLocalFiles()
}

func TestSizeLimit(t *testing.T) {
	f := newFixture(t)
	f.write("big", bytes.Repeat([]byte{7}, 1000))
	_, err := f.fetch("big", nil, func(o *Options) { o.MaxBytes = 999 })
	wantError(t, err, "too_large", 2)
	if !strings.Contains(err.Error(), "1000") || !strings.Contains(err.Error(), "999") || !strings.Contains(err.Error(), "--max-bytes") {
		t.Fatalf("unclear message: %v", err)
	}
	f.noLocalFiles()
	if _, err = f.fetch("big", nil, func(o *Options) { o.MaxBytes = 1000 }); err != nil {
		t.Fatalf("a file exactly at the limit: %v", err)
	}
	os.Remove(filepath.Join(f.out, "result.bin"))
	for _, limit := range []int64{-1, HardMaxBytes + 1} {
		_, err = f.fetch("big", nil, func(o *Options) { o.MaxBytes = limit })
		wantError(t, err, "invalid_input", 2)
	}
	if _, err = f.fetch("big", nil, func(o *Options) { o.MaxBytes = HardMaxBytes }); err != nil {
		t.Fatalf("the hard ceiling itself is allowed: %v", err)
	}
}

// The client enforces the limit on its own: a cloud that ignores it, or lies
// about the size, still cannot make it store more than it asked for.
func TestClientEnforcesLimitWithoutTrustingTheCloud(t *testing.T) {
	f := newFixture(t)
	liar := func(_ context.Context, _ string, stdout, _ io.Writer) error {
		header, _ := json.Marshal(Header{Protocol: Protocol, Path: "x", Bytes: 5000})
		stdout.Write(append(header, '\n'))
		stdout.Write(bytes.Repeat([]byte("z"), 5000))
		return nil
	}
	_, err := Fetch(context.Background(), liar, Options{Session: session, Path: "x", MaxBytes: 4999, Dest: filepath.Join(f.out, "r")})
	wantError(t, err, "too_large", 2)
	f.noLocalFiles()
	// More bytes than the header declared are never accepted either.
	extra := func(_ context.Context, _ string, stdout, _ io.Writer) error {
		header, _ := json.Marshal(Header{Protocol: Protocol, Path: "x", Bytes: 3})
		trailer, _ := json.Marshal(Trailer{SHA256: sum([]byte("abc")), Bytes: 3})
		stdout.Write(append(header, '\n'))
		stdout.Write([]byte("abc"))
		stdout.Write(append(trailer, '\n'))
		stdout.Write([]byte("more"))
		return nil
	}
	_, err = Fetch(context.Background(), extra, Options{Session: session, Path: "x", Dest: filepath.Join(f.out, "r")})
	wantError(t, err, "protocol_error", 1)
	f.noLocalFiles()
}

func lastLineSha(stream []byte, replacement string) []byte {
	i := bytes.LastIndex(bytes.TrimRight(stream, "\n"), []byte("\n"))
	var trailer Trailer
	json.Unmarshal(stream[i+1:], &trailer)
	trailer.SHA256 = replacement
	line, _ := json.Marshal(trailer)
	return append(append([]byte{}, stream[:i+1]...), append(line, '\n')...)
}

func TestChecksumMismatchFailsAndDeletesPartialFile(t *testing.T) {
	f := newFixture(t)
	payload := bytes.Repeat([]byte("patch\n"), 5000)
	f.write("p.mbox", payload)
	// The session's checksum disagrees with the bytes that arrived.
	_, err := f.fetch("p.mbox", func(s []byte) []byte { return lastLineSha(s, strings.Repeat("0", 64)) })
	wantError(t, err, "checksum_mismatch", 1)
	f.noLocalFiles()
	// A byte flipped in transit under the session's honest checksum.
	_, err = f.fetch("p.mbox", func(s []byte) []byte {
		s = append([]byte{}, s...)
		s[bytes.IndexByte(s, '\n')+1+100] ^= 0xff
		return s
	})
	wantError(t, err, "checksum_mismatch", 1)
	f.noLocalFiles()
	// A malformed checksum is a protocol failure, not a pass.
	_, err = f.fetch("p.mbox", func(s []byte) []byte { return lastLineSha(s, "nothex") })
	wantError(t, err, "protocol_error", 1)
	f.noLocalFiles()
	// A pre-existing destination survives every failed attempt untouched.
	dest := filepath.Join(f.out, "keep")
	os.WriteFile(dest, []byte("mine"), 0o600)
	_, err = f.fetch("p.mbox", func(s []byte) []byte { return lastLineSha(s, strings.Repeat("1", 64)) }, func(o *Options) { o.Dest, o.Force = dest, true })
	wantError(t, err, "checksum_mismatch", 1)
	if data, _ := os.ReadFile(dest); string(data) != "mine" {
		t.Fatalf("destination damaged: %q", data)
	}
	entries, _ := os.ReadDir(f.out)
	if len(entries) != 1 {
		t.Fatalf("temporary file left behind: %v", entries)
	}
}

func TestTruncatedStreamFailsAndDeletesPartialFile(t *testing.T) {
	f := newFixture(t)
	f.write("p.mbox", bytes.Repeat([]byte("patch\n"), 5000))
	for name, cut := range map[string]func([]byte) []byte{
		"mid-body":   func(s []byte) []byte { return s[:len(s)/2] },
		"no trailer": func(s []byte) []byte { return s[:bytes.LastIndex(bytes.TrimRight(s, "\n"), []byte("\n"))+1] },
		"half trailer": func(s []byte) []byte {
			return s[:len(s)-10]
		},
		"body only": func(s []byte) []byte { return s[:bytes.IndexByte(s, '\n')+1] },
	} {
		_, err := f.fetch("p.mbox", cut)
		wantError(t, err, "incomplete_transfer", 1)
		if !strings.Contains(err.Error(), "nothing was saved") {
			t.Fatalf("%s: %v", name, err)
		}
		f.noLocalFiles()
	}
	// The stream ends inside the header.
	_, err := f.fetch("p.mbox", func(s []byte) []byte { return s[:10] })
	wantError(t, err, "unavailable", 5)
	f.noLocalFiles()
}

func TestOlderOrUnreachableCloudComputerIsUnavailable(t *testing.T) {
	f := newFixture(t)
	old := func(_ context.Context, _ string, _ io.Writer, stderr io.Writer) error {
		stderr.Write([]byte("expected launch or attach\n"))
		return &commandstream.ExitError{Code: 1}
	}
	_, err := Fetch(context.Background(), old, Options{Session: session, Path: "x", Dest: filepath.Join(f.out, "r")})
	wantError(t, err, "unavailable", 5)
	dropped := func(context.Context, string, io.Writer, io.Writer) error { return io.ErrUnexpectedEOF }
	_, err = Fetch(context.Background(), dropped, Options{Session: session, Path: "x", Dest: filepath.Join(f.out, "r")})
	wantError(t, err, "unavailable", 5)
	f.noLocalFiles()
}

func TestTransportDroppingAfterTheBodyIsNotASuccess(t *testing.T) {
	f := newFixture(t)
	f.write("x", []byte("data"))
	inner := f.runner(nil)
	run := func(ctx context.Context, command string, stdout, stderr io.Writer) error {
		inner(ctx, command, stdout, stderr)
		return io.ErrClosedPipe
	}
	_, err := Fetch(context.Background(), run, Options{Session: session, Path: "x", Dest: filepath.Join(f.out, "r")})
	wantError(t, err, "unavailable", 5)
	f.noLocalFiles()
}

func TestCancellationAndTimeout(t *testing.T) {
	f := newFixture(t)
	f.write("x", []byte("data"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Fetch(ctx, f.runner(nil), Options{Session: session, Path: "x", Dest: filepath.Join(f.out, "r")})
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		var e *Error
		if !errors.As(err, &e) || e.Exit != 5 {
			t.Fatalf("got %v", err)
		}
	}
	f.noLocalFiles()
}

func TestNeverOverwritesWithoutForce(t *testing.T) {
	f := newFixture(t)
	f.write("x", []byte("new"))
	dest := filepath.Join(f.out, "mine")
	os.WriteFile(dest, []byte("old"), 0o600)
	// Refused up front, before anything is transferred.
	if _, err := ResolveDest(dest, "x", f.out, false); err == nil {
		t.Fatal("existing file accepted")
	} else {
		wantError(t, err, "conflict", 6)
	}
	// Refused at the end too, when the file appeared during the transfer.
	_, err := f.fetch("x", nil, func(o *Options) { o.Dest = dest })
	wantError(t, err, "conflict", 6)
	if data, _ := os.ReadFile(dest); string(data) != "old" {
		t.Fatalf("overwritten: %q", data)
	}
	entries, _ := os.ReadDir(f.out)
	if len(entries) != 1 {
		t.Fatalf("temporary file left behind: %v", entries)
	}
	// Force replaces atomically.
	got, err := f.fetch("x", nil, func(o *Options) { o.Dest, o.Force = dest, true })
	if err != nil || got.LocalPath != dest {
		t.Fatal(got, err)
	}
	if data, _ := os.ReadFile(dest); string(data) != "new" {
		t.Fatalf("not replaced: %q", data)
	}
}

func TestResolveDest(t *testing.T) {
	cwd := t.TempDir()
	dir := filepath.Join(cwd, "d")
	os.Mkdir(dir, 0o700)
	cases := []struct {
		output, remote, want string
	}{
		{"", "out/a.mbox", filepath.Join(cwd, "a.mbox")},
		{"", "/root/.fen/x/b.bundle", filepath.Join(cwd, "b.bundle")},
		{"c.txt", "a", filepath.Join(cwd, "c.txt")},
		{dir, "out/a.mbox", filepath.Join(dir, "a.mbox")},
		{"d/", "out/a.mbox", filepath.Join(dir, "a.mbox")},
		{filepath.Join(dir, "z"), "a", filepath.Join(dir, "z")},
	}
	for _, c := range cases {
		got, err := ResolveDest(c.output, c.remote, cwd, false)
		if err != nil || got != c.want {
			t.Fatalf("%+v: %q %v", c, got, err)
		}
	}
	for _, c := range [][2]string{{"-", "a"}, {"missing/x", "a"}, {"nope/", "a"}, {"", "."}, {"", ".."}, {"bad\x00", "a"}} {
		if _, err := ResolveDest(c[0], c[1], cwd, false); err == nil {
			t.Fatalf("%q accepted", c)
		} else {
			wantError(t, err, "invalid_input", 2)
		}
	}
	// An existing directory is never replaced, even with force.
	if _, err := ResolveDest(dir, "d", filepath.Dir(dir), true); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(dir, "d"), 0o700)
	_, err := ResolveDest(dir, "d", cwd, true)
	wantError(t, err, "invalid_input", 2)
}

func TestRemoteErrorsKeepTheirCode(t *testing.T) {
	f := newFixture(t)
	run := func(_ context.Context, _ string, _ io.Writer, stderr io.Writer) error {
		stderr.Write([]byte("noise\n{\"error\":{\"code\":\"not_found\",\"message\":\"File not found in the session directory\",\"exit_code\":4}}\n"))
		return &commandstream.ExitError{Code: 4}
	}
	_, err := Fetch(context.Background(), run, Options{Session: session, Path: "x", Dest: filepath.Join(f.out, "r")})
	wantError(t, err, "not_found", 4)
}

func TestShellQuotingThroughTheRealCommandLine(t *testing.T) {
	f := newFixture(t)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(f.home, ".local/fennec/bin/fennec-terminal")
	os.MkdirAll(filepath.Dir(entry), 0o700)
	os.WriteFile(entry, []byte("#!/bin/sh\nexec "+strconv.Quote(binary)+" \"$@\"\n"), 0o700)
	name := "it's a $(touch pwned) `x` \"q\" & name.mbox"
	f.write("dir with space/"+name, []byte("quoted"))
	run := func(ctx context.Context, command string, stdout, stderr io.Writer) error {
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
		cmd.Env = append(os.Environ(), "HOME="+f.home, "SESSIONDOWNLOAD_HELPER=1")
		cmd.Stdout, cmd.Stderr = stdout, stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return &commandstream.ExitError{Code: exit.ExitCode()}
		}
		return err
	}
	got, err := Fetch(context.Background(), run, Options{Session: session, Path: "dir with space/" + name, Dest: filepath.Join(f.out, "r")})
	if err != nil || got.SHA256 != sum([]byte("quoted")) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(f.home, "pwned")); err == nil {
		t.Fatal("shell injection")
	}
	// A failure on the far side arrives with its code through a real process.
	_, err = Fetch(context.Background(), run, Options{Session: session, Path: "../x", Dest: filepath.Join(f.out, "r2")})
	wantError(t, err, "invalid_input", 2)
}

func TestCommandArguments(t *testing.T) {
	f := newFixture(t)
	f.write("a", []byte("a"))
	for _, args := range [][]string{
		nil,
		{"--session", session},
		{"--session", session, "--", "a", "b"},
		{"--session", session, "--max-bytes", "x", "--", "a"},
		{"--session", session, "--max-bytes", "0", "--", "a"},
		{"--session", session, "--bogus", "--", "a"},
	} {
		var out, errOut bytes.Buffer
		if code := Command(context.Background(), f.home, args, &out, &errOut); code != 2 || out.Len() != 0 {
			t.Fatalf("%v: code %d stdout %q stderr %q", args, code, out.String(), errOut.String())
		}
		var wrapper struct{ Error Error }
		if json.Unmarshal(errOut.Bytes(), &wrapper) != nil || wrapper.Error.Code != "invalid_input" || wrapper.Error.Exit != 2 {
			t.Fatalf("%v: %s", args, errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := Command(context.Background(), f.home, []string{"--session", session, "--", "a"}, &out, &errOut); code != 0 || errOut.Len() != 0 {
		t.Fatalf("code %d %s", code, errOut.String())
	}
	want := fmt.Sprintf("{\"fennec_download\":1,\"path\":\"a\",\"bytes\":1}\na{\"sha256\":\"%s\",\"bytes\":1}\n", sum([]byte("a")))
	if out.String() != want {
		t.Fatalf("wire format changed:\n%q\n%q", out.String(), want)
	}
}

// The session side never writes a trailer for a file that changed under it.
func TestNoTrailerWhenTheFileChangesWhileStreaming(t *testing.T) {
	f := newFixture(t)
	path := f.write("growing", bytes.Repeat([]byte("x"), 1<<20))
	writer := &growOnce{path: path}
	err := Serve(context.Background(), f.home, session, "growing", DefaultMaxBytes, writer)
	var e *Error
	if !errors.As(err, &e) || e.Code != "file_changed" || e.Exit != 1 {
		t.Fatalf("got %v", err)
	}
	if bytes.Contains(writer.data, []byte(`"sha256"`)) {
		t.Fatal("trailer written for a changed file")
	}
}

// growOnce appends to the file after the first write that reaches it.
type growOnce struct {
	path string
	data []byte
	done bool
}

func (g *growOnce) Write(p []byte) (int, error) {
	g.data = append(g.data, p...)
	if !g.done && len(g.data) > 1<<16 {
		g.done = true
		file, _ := os.OpenFile(g.path, os.O_APPEND|os.O_WRONLY, 0)
		file.WriteString("more")
		file.Close()
	}
	return len(p), nil
}
