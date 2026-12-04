package cli

import (
	"encoding/json"
	"testing"
)

func TestProviderSaveAllowedOnlyAddsPresets(t *testing.T) {
	cases := []struct {
		path, body string
		want       bool
	}{
		{"/api/provider/on", `{"id":"openrouter"}`, true},
		{"/api/provider/save", `{"id":"openrouter","name":"OpenRouter","preset":"openrouter","key":"k","new":true}`, true},
		{"/api/provider/save", `{"id":"openrouter","preset":"openrouter","key":"k"}`, false},
		{"/api/provider/save", `{"id":"openrouter","from":"openrouter","preset":"openrouter","new":true}`, false},
		{"/api/provider/save", `{"id":"box","name":"Box","chat":"http://127.0.0.1:9/v1","new":true}`, false},
		{"/api/provider/save", `{"id":"other","preset":"openrouter","new":true}`, false},
		{"/api/provider/save", `not json`, false},
	}
	for _, c := range cases {
		if got := providerSaveAllowed(c.path, json.RawMessage(c.body)); got != c.want {
			t.Errorf("providerSaveAllowed(%s, %s) = %v, want %v", c.path, c.body, got, c.want)
		}
	}
}
