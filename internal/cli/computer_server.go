package cli

import (
	"context"
	"errors"
	"fennec/internal/computer"
	"fennec/internal/terminalstream"
	"log"
	"net"
)

func installComputerServer(ctx context.Context, services *daemonServices) {
	go func() {
		err := computer.ServeLocal(ctx, services.home, func(ctx context.Context) (net.Conn, error) {
			if _, _, _, ok := services.account.Session(); !ok {
				return nil, errors.New("sign in to Fennec")
			}
			services.mu.Lock()
			channel := services.channel
			services.mu.Unlock()
			if channel == nil {
				return nil, errors.New("cloud computer is connecting")
			}
			transport, err := channel.get(ctx)
			if err != nil {
				return nil, err
			}
			return transport.DialSocket(ctx, terminalstream.SocketComputer, "")
		})
		if err != nil {
			log.Printf("computer bridge: %v", err)
		}
	}()
}
