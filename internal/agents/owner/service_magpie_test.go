package owner

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestServiceMagpieUsesScopedTokenAndRechecksAuthority(t *testing.T) {
	var requests atomic.Int64
	endpoint := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		if request.Header.Get("Authorization") != "Bearer fixture-scoped-token" {
			t.Error("wrong credential")
		}
		response.WriteHeader(http.StatusOK)
	}))
	defer endpoint.Close()
	revoked := false
	client, err := NewServiceMagpie(endpoint.URL+"/v1", "fixture-scoped-token", "codex/fixture", func() error {
		if revoked {
			return errors.New("revoked")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	request, err := client.request(context.Background(), "GET", "/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	revoked = true
	if _, err := client.request(context.Background(), "GET", "/models", nil); err == nil {
		t.Fatal("revoked account retained access")
	}
	if requests.Load() != 1 {
		t.Fatal("unexpected outbound request")
	}
	options := []string{"another/provider"}
	client.options.Store(&options)
	if candidates := client.candidates(); len(candidates) != 1 || candidates[0] != "codex/fixture" {
		t.Fatal("scoped owner switched to an unconfigured model")
	}
}

func TestServiceToolDefinitionsExcludeOtherGroups(t *testing.T) {
	runner := Runner{ToolNames: []string{"post", "thread", "form"}}
	definitions := runner.toolDefinitions()
	if len(definitions) != 3 {
		t.Fatalf("unexpected tools: %#v", definitions)
	}
	for _, definition := range definitions {
		name := definition["function"].(map[string]any)["name"].(string)
		if name != "post" && name != "thread" && name != "form" {
			t.Fatal("unexpected tool", name)
		}
	}
}
