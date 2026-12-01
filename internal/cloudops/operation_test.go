package cloudops

import (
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
