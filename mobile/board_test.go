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

func TestKnowledgeReadRoutes(t *testing.T) {
	for _, path := range []string{"/v1/projects/fennec-c98514/knowledge/index", "/v1/projects/fennec-c98514/knowledge/index/40", "/v1/projects/fennec-c98514/knowledge/doc/decisions/one"} {
		if !knowledgeRead.MatchString(path) {
			t.Fatalf("knowledge read is not bounded: %s", path)
		}
	}
	for _, path := range []string{"/v1/projects/x/knowledge", "/v1/projects/x/knowledge/index/no", "/v1/projects/x/requests/1"} {
		if knowledgeRead.MatchString(path) {
			t.Fatalf("unrelated read matched: %s", path)
		}
	}
}

func TestMobileProjectionKeepsDedicatedListChannel(t *testing.T) {
	for _, path := range []string{
		"/v1/projects/fennec/requests",
		"/v1/projects/fennec/requests?view=mobile",
		"/v1/projects/fennec/requests?view=mobile&paged=1&done_limit=20",
		"/v1/projects/fennec/requests?view=mobile&paged=1&status=resolved&offset=20&limit=30",
	} {
		if !requestList.MatchString(path) {
			t.Fatalf("bulk list lost its dedicated channel: %s", path)
		}
	}
	if requestList.MatchString("/v1/projects/fennec/requests/1?view=mobile") {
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

func TestBoardWireSizeModelsCompressedReadsOnly(t *testing.T) {
	data := []byte(strings.Repeat(`{"body":"A repeated thread message"}`, 1000))
	if got := BoardResponseWireSize("GET", data); got >= len(data)/10 || got < 20 {
		t.Fatalf("invalid compressed size: %d", got)
	}
	for _, method := range []string{"POST", "PATCH"} {
		if got := BoardResponseWireSize(method, data); got != len(data) {
			t.Fatalf("%s: %d != %d", method, got, len(data))
		}
	}
}
