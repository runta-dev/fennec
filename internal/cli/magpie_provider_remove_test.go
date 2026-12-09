package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

// fakeMagpie answers like Magpie: an account provider exists while it has
// sign-ins, and deleting a provider that does not exist is "no provider".
type fakeMagpie struct {
	logins []string
	calls  []string
}

func (f *fakeMagpie) call(_ context.Context, method, path string, body json.RawMessage) (json.RawMessage, error) {
	f.calls = append(f.calls, method+" "+path)
	switch path {
	case "/api/providers":
		if len(f.logins) == 0 {
			return json.RawMessage(`{"providers":[]}`), nil
		}
		logins := []map[string]string{}
		for _, user := range f.logins {
			logins = append(logins, map[string]string{"user": user})
		}
		return json.Marshal(map[string]any{"providers": []any{map[string]any{"id": "codex", "account": map[string]any{"agent": "codex", "logins": logins}}}})
	case "/api/provider/delete":
		if len(f.logins) == 0 {
			return nil, fmt.Errorf(`no provider "codex"`)
		}
		return json.RawMessage(`{}`), nil
	case "/api/login/forget":
		var in struct{ User string }
		_ = json.Unmarshal(body, &in)
		f.logins = slices.DeleteFunc(f.logins, func(u string) bool { return u == in.User })
		return json.RawMessage(`{}`), nil
	}
	return nil, fmt.Errorf("unexpected %s", path)
}

// FEN-1264: the delete runs before the sign-outs (after them Magpie no
// longer lists the account), and an account Magpie no longer lists still
// goes on to the cloud deletion.
func TestRemoveMagpieProviderDeletesBeforeSigningOut(t *testing.T) {
	f := &fakeMagpie{logins: []string{"a@example.com", "b@example.com"}}
	agent, forgotten, err := removeMagpieProvider(context.Background(), f.call, "codex", json.RawMessage(`{"id":"codex"}`))
	if err != nil || agent != "codex" || forgotten != 2 {
		t.Fatalf("agent=%q forgotten=%d err=%v calls=%v", agent, forgotten, err, f.calls)
	}
	if want := []string{"GET /api/providers", "POST /api/provider/delete", "POST /api/login/forget", "POST /api/login/forget"}; !slices.Equal(f.calls, want) {
		t.Fatalf("calls %v, want %v", f.calls, want)
	}
	gone := &fakeMagpie{}
	agent, _, err = removeMagpieProvider(context.Background(), gone.call, "codex", json.RawMessage(`{"id":"codex"}`))
	if err != nil || agent != "codex" {
		t.Fatalf("an account Magpie no longer lists stopped the removal: agent=%q err=%v", agent, err)
	}
}

func TestRemoveMagpieProviderKeepsOtherErrors(t *testing.T) {
	failing := func(_ context.Context, method, path string, _ json.RawMessage) (json.RawMessage, error) {
		if path == "/api/providers" {
			return json.RawMessage(`{"providers":[{"id":"deepseek"}]}`), nil
		}
		return nil, fmt.Errorf(`no provider "deepseek"`)
	}
	if _, _, err := removeMagpieProvider(context.Background(), failing, "deepseek", json.RawMessage(`{"id":"deepseek"}`)); err == nil {
		t.Fatal("a key provider Magpie could not delete reported success")
	}
}

// FEN-1264: an import has Magpie fetch the new account's list now (?wait);
// the gateway fetched it only once a minute, so Codex imported after
// Remove provider offered no model for about a minute.
func TestListNewAccountModelsAsksMagpieToFetchNow(t *testing.T) {
	var got []string
	call := func(_ context.Context, method, path string, _ json.RawMessage) (json.RawMessage, error) {
		got = append(got, method+" "+path)
		return json.RawMessage(`{"providers":[]}`), nil
	}
	if _, err := listNewAccountModels(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	if want := []string{"GET /api/providers?wait=1"}; !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
}
