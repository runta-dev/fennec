package runta

import (
	"context"
	"fennec/internal/sshtransport"
	"fmt"
	"io"
	"net"
	"strconv"
)

// ProxySSHStdio connects to host:port using the shared proxy-aware SSH TCP
// dialer (HTTP CONNECT when configured, direct otherwise) and relays bytes
// between in/out and the connection for OpenSSH's ProxyCommand. It fails
// closed: allow must accept the destination.
func ProxySSHStdio(ctx context.Context, host, port string, allow func(host, port string) bool, noDelay bool, in io.Reader, out io.Writer) error {
	if number, err := strconv.Atoi(port); host == "" || err != nil || number < 1 || number > 65535 || strconv.Itoa(number) != port || allow == nil || !allow(host, port) {
		return fmt.Errorf("refusing unexpected SSH target %s:%s", host, port)
	}
	dialCtx, cancel := context.WithTimeout(ctx, sshtransport.ProxyHandshakeTimeout)
	conn, err := sshtransport.DialTCP(dialCtx, net.JoinHostPort(host, port), noDelay)
	cancel()
	if err != nil {
		return err
	}
	defer conn.Close()

	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	go func() {
		_, copyErr := io.Copy(conn, in)
		if copyErr != nil {
			_ = conn.Close()
			return
		}
		if cw, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()

	_, err = io.Copy(out, conn)
	_ = conn.Close()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
