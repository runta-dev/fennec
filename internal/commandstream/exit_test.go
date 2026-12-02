package commandstream

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestRemoteExitStatus(t *testing.T) {
	for _, c := range []struct {
		err    error
		code   int
		exited bool
	}{
		{fmt.Errorf("%w: curl: (28)", &ExitError{Code: 28}), 28, true},
		{fmt.Errorf("%w: output", &ssh.ExitError{}), 0, true},
		{fmt.Errorf("remote command outcome unknown: %w", errors.New("EOF")), 0, false},
		{context.Canceled, 0, false},
	} {
		if code, exited := RemoteExitStatus(c.err); code != c.code || exited != c.exited {
			t.Errorf("%v: got (%d, %v), want (%d, %v)", c.err, code, exited, c.code, c.exited)
		}
	}
}
