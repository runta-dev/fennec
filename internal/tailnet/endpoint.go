package tailnet

import (
	"context"
	"errors"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"net"
	"os"
	"strconv"
)

// WorkerEndpoint returns only an enrolled worker, with its pinned host key.
// The private signer stays in the server; callers expose signing, never key bytes.
func WorkerEndpoint(home, id string) (Computer, ssh.Signer, ssh.PublicKey, error) {
	p := paths{home}
	var worker Computer
	for _, entry := range loadComputers(p) {
		if entry.ID == id {
			worker = entry
			break
		}
	}
	if worker.ID == "" {
		return worker, nil, nil, errors.New("worker is not registered")
	}
	data, err := os.ReadFile(p.key())
	if err != nil {
		return worker, nil, nil, err
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return worker, nil, nil, err
	}
	check, err := knownhosts.New(p.knownHosts())
	if err != nil {
		return worker, nil, nil, err
	}
	data, err = os.ReadFile(p.knownHosts())
	if err != nil {
		return worker, nil, nil, err
	}
	address := net.JoinHostPort(worker.Host, strconv.Itoa(portOr22(worker.Port)))
	for len(data) > 0 {
		_, _, key, _, rest, parseErr := ssh.ParseKnownHosts(data)
		if parseErr != nil {
			break
		}
		data = rest
		if check(address, &net.TCPAddr{IP: net.ParseIP(worker.Host), Port: portOr22(worker.Port)}, key) == nil {
			return worker, signer, key, nil
		}
	}
	return worker, nil, nil, errors.New("worker host key is not pinned")
}

func DialWorker(ctx context.Context, home, id string) (net.Conn, error) {
	for _, worker := range loadComputers(paths{home}) {
		if worker.ID == id {
			return dialTailnet(ctx, paths{home}, worker.Host, portOr22(worker.Port))
		}
	}
	return nil, errors.New("worker is not registered")
}
