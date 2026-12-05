//go:build !linux

package computer

import (
	"context"
	"errors"
	"io"
	"net"
)

func DialService(context.Context, string) (net.Conn, error) {
	return nil, errors.New("cloud browser requires Linux")
}

func Command(context.Context, string, []string, io.Writer) error {
	return errors.New("run this command on the cloud computer")
}

func EnsureFreshService(context.Context, string)  {}
func EnsureSharedBrowser(context.Context, string) {}
