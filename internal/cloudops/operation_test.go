package cloudops

import (
	"fennec/internal/setup"
	"strings"
	"testing"
)

// FEN-468: list_wait holds at most MaxListWait and takes a short stamp.
func TestListWaitValidation(t *testing.T) {
	for _, c := range []struct {
		op Operation
		ok bool
	}{
		{Operation{Kind: "list_wait"}, true},
		{Operation{Kind: "list_wait", Since: "abc", WaitMS: 25000}, true},
		{Operation{Kind: "list_wait", WaitMS: 31000}, false},
		{Operation{Kind: "list_wait", WaitMS: -1}, false},
		{Operation{Kind: "list_wait", Since: strings.Repeat("a", 65)}, false},
	} {
		if err := c.op.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.op, err)
		}
	}
}

// native_account reads sign-in state for opencode; model listing and
// selection stay unsupported for it.
func TestNativeAccountAcceptsOpencode(t *testing.T) {
	for _, c := range []struct {
		kind string
		ok   bool
	}{
		{"native_account", true},
		{"native_models", false},
		{"native_model_set", false},
	} {
		op := Operation{Kind: c.kind, NativeModel: &setup.NativeModelSelection{Agent: "opencode"}}
		if err := op.Validate(); (err == nil) != c.ok {
			t.Fatalf("%s opencode: err = %v, want ok = %v", c.kind, err, c.ok)
		}
	}
}
