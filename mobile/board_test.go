package fennecmobile

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMobileProjectionKeepsDedicatedListChannel(t *testing.T) {
	for _, path := range []string{
		"/v1/workspaces/fennec/requests",
		"/v1/workspaces/fennec/requests?view=mobile&paged=1&done_limit=20",
		"/v1/projects/fennec/requests",
		"/v1/projects/fennec/requests?view=mobile",
		"/v1/projects/fennec/requests?view=mobile&paged=1&done_limit=20",
		"/v1/projects/fennec/requests?view=mobile&paged=1&status=resolved&offset=20&limit=30",
	} {
		if !requestList.MatchString(path) {
			t.Fatalf("bulk list lost its dedicated channel: %s", path)
		}
	}
	if requestList.MatchString("/v1/projects/fennec/requests/1?view=mobile") || requestList.MatchString("/v1/workspaces/fennec/requests/1?view=mobile") {
		t.Fatal("detail should reuse the resident channel")
	}
}

func TestBoardReadScriptCompressesAndPreservesFailures(t *testing.T) {
	home := t.TempDir()
	binary := filepath.Join(home, ".local/fennec/bin/fennec-terminal")
	if err := os.MkdirAll(filepath.Dir(binary), 0700); err != nil {
		t.Fatal(err)
	}
	fixture := "#!/bin/sh\n[ \"$1 $2 $3\" = 'board-call GET /v1/projects' ] || exit 3\nprintf '[{\"id\":\"project\"}]'\n"
	if err := os.WriteFile(binary, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	script, err := boardReadScript("/v1/projects")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("bash", "-c", script)
	command.Env = append(os.Environ(), "HOME="+home)
	raw, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	decoded, err := io.ReadAll(reader)
	if err != nil || string(decoded) != `[{"id":"project"}]` {
		t.Fatalf("decoded %q: %v", decoded, err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho 'board-call: 500 unavailable' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	command = exec.Command("bash", "-c", script)
	command.Env = append(os.Environ(), "HOME="+home)
	if raw, err := command.CombinedOutput(); err == nil || !bytes.Contains(raw, []byte("500 unavailable")) {
		t.Fatalf("failure lost: %q %v", raw, err)
	}
	if _, err := boardReadScript("/v1/x'; touch /tmp/unsafe"); err == nil {
		t.Fatal("unsafe path accepted")
	}
}

func TestBoardScriptQuotesOnlySafePaths(t *testing.T) {
	for _, path := range []string{"/v1/projects/demo/ingestions?include_retired=1", "/v1/projects/demo/ingestions?include_retired=1&view=summary", "/v1/projects/demo/ingestions/check?before=12&limit=20"} {
		if _, err := boardScript("GET", path); err != nil {
			t.Fatal(err)
		}
	}
	script, err := boardScript("GET", "/v1/projects/this/requests/124")
	if err != nil || !strings.Contains(script, "board-call GET '/v1/projects/this/requests/124'") {
		t.Fatalf("script = %q, %v", script, err)
	}
	for _, path := range []string{"/v1/x'; rm -rf ~", "/v1/../etc", "/v2/projects", "/v1/a b", "/v1/$(id)"} {
		if _, err := boardScript("GET", path); err == nil {
			t.Errorf("%q was accepted", path)
		}
	}
	if _, err := boardScript("PUT", "/v1/projects"); err == nil {
		t.Error("PUT was accepted")
	}
}

func TestBoardErrorKeepsTheBoardsMessage(t *testing.T) {
	if got := boardError(errors.New("board-call: 409 conflict")).Error(); got != "conflict" {
		t.Fatalf("got %q", got)
	}
	if got := boardError(errors.New("ssh: handshake failed")).Error(); got != "ssh: handshake failed" {
		t.Fatalf("got %q", got)
	}
}

func TestBoardFallsBackToProjectRoutesOnlyWhenTheRouteIsMissing(t *testing.T) {
	for path, want := range map[string]string{
		"/v1/workspaces":                              "/v1/projects",
		"/v1/workspaces/p/requests?view=mobile":       "/v1/projects/p/requests?view=mobile",
		"/v1/workspaces/workspaces/main/bare/last/80": "/v1/projects/workspaces/main/bare/last/80",
		"/v1/time_zone":                               "/v1/time_zone",
		"/v1/workspacesx":                             "/v1/workspacesx",
	} {
		if got := legacyBoardPath(path); got != want {
			t.Errorf("legacyBoardPath(%q) = %q, want %q", path, got, want)
		}
	}
	// board.Call prints "board-call: <code> <message>"; a path the mux has no
	// route for has no message, a missing workspace says "not found".
	if !routeMissing(errors.New("board-call: 404 ")) || !routeMissing(errors.New("fennec-terminal: board-call: 404")) {
		t.Error("a 404 without a message is a missing route")
	}
	for _, text := range []string{"board-call: 404 not found", "board-call: 409 conflict", "ssh: handshake failed", "board-call: 4040"} {
		if routeMissing(errors.New(text)) {
			t.Errorf("%q is not a missing route", text)
		}
	}
}
