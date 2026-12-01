package board

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBoardResponseCompression(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Compressed board"})
	if err != nil {
		t.Fatal(err)
	}
	for index := range 12 {
		if _, err := store.CreateRequest(project.ID, "person", fmt.Sprintf("Request %d", index), strings.Repeat("List text. ", 30)); err != nil {
			t.Fatal(err)
		}
	}
	handler := store.Handler()
	path := "/v1/projects/" + project.ID + "/requests"
	identity := httptest.NewRecorder()
	handler.ServeHTTP(identity, httptest.NewRequest("GET", "http://board.fennec"+path, nil))
	for _, encoding := range []string{"gzip", "br, gzip", "gzip;q=0.5"} {
		t.Run(encoding, func(t *testing.T) {
			request := httptest.NewRequest("GET", "http://board.fennec"+path, nil)
			request.Header.Set("Accept-Encoding", encoding)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK || response.Header().Get("Content-Encoding") != "gzip" || response.Header().Get("Vary") != "Accept-Encoding" {
				t.Fatalf("status=%d headers=%v", response.Code, response.Header())
			}
			reader, err := gzip.NewReader(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(reader)
			reader.Close()
			if err != nil || !bytes.Equal(data, identity.Body.Bytes()) {
				t.Fatalf("response changed or gzip trailer missing: %v", err)
			}
		})
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	request, _ := http.NewRequest("GET", server.URL+path, nil)
	request.Host = "board.fennec"
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || !response.Uncompressed || !bytes.Equal(data, identity.Body.Bytes()) {
		t.Fatalf("standard board client decoding: uncompressed=%v error=%v", response.Uncompressed, err)
	}
}

func TestBoardCompressionPreservesIdentityResponses(t *testing.T) {
	for _, encoding := range []string{"", "br", "gzip;q=0", "gzip;q=bogus", "gzip;q=NaN", "gzip;q=2"} {
		header := http.Header{"Accept-Encoding": []string{encoding}}
		if acceptsGzip(header) {
			t.Fatalf("unsupported encoding accepted: %q", encoding)
		}
	}
	if !acceptsGzip(http.Header{"Accept-Encoding": []string{"br", "gzip"}}) {
		t.Fatal("multiple header values ignored")
	}
	for _, test := range []struct {
		name, contentType, body string
		status                  int
	}{
		{"small", "application/json", `{"ok":true}`, 0},
		{"binary", "application/octet-stream", strings.Repeat("data", 1024), 0},
		{"error", "application/json", strings.Repeat("error", 1024), http.StatusNotFound},
		{"no content", "application/json", "", http.StatusNoContent},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			response := &compressedResponse{ResponseWriter: recorder}
			response.Header().Set("Content-Type", test.contentType)
			if test.status != 0 {
				response.WriteHeader(test.status)
			}
			if test.body != "" {
				response.Write([]byte(test.body))
			}
			response.close()
			if recorder.Body.String() != test.body || recorder.Header().Get("Content-Encoding") != "" {
				t.Fatal("identity response changed")
			}
			if test.status != 0 && recorder.Code != test.status {
				t.Fatal("status changed")
			}
		})
	}
}
