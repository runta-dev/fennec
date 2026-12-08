// Package sshmachine is a minimal SSH server used as a connected machine in
// Fenbase tests and the mock-provider benchmark. It accepts one client key,
// runs exec requests with /bin/sh -c in its directory and refuses shells,
// PTYs and port forwarding.
package sshmachine

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/crypto/ssh"
)

type Machine struct {
	Address      string
	User         string
	HostKey      string
	IdentityFile string
	Directory    string
	listener     net.Listener
	mu           sync.Mutex
	Commands     []string
}

// Start listens on loopback and writes the client identity under directory.
func Start(directory string) (*Machine, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	_, hostPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPrivate)
	if err != nil {
		return nil, err
	}
	_, clientPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	clientSigner, err := ssh.NewSignerFromKey(clientPrivate)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(clientPrivate, "fenbase test machine client")
	if err != nil {
		return nil, err
	}
	keys := filepath.Join(directory, ".keys")
	if err = os.MkdirAll(keys, 0700); err != nil {
		return nil, err
	}
	identity := filepath.Join(keys, "client_key")
	if err = os.WriteFile(identity, pem.EncodeToMemory(block), 0600); err != nil {
		return nil, err
	}
	allowed := clientSigner.PublicKey().Marshal()
	config := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if meta.User() == "agent" && string(key.Marshal()) == string(allowed) {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	config.AddHostKey(hostSigner)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	machine := &Machine{Address: listener.Addr().String(), User: "agent", HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostSigner.PublicKey()))), IdentityFile: identity, Directory: directory, listener: listener}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go machine.serve(connection, config)
		}
	}()
	return machine, nil
}

func (machine *Machine) Close() error { return machine.listener.Close() }

// Executed returns the commands the machine ran, in order.
func (machine *Machine) Executed() []string {
	machine.mu.Lock()
	defer machine.mu.Unlock()
	return append([]string{}, machine.Commands...)
}

func (machine *Machine) serve(connection net.Conn, config *ssh.ServerConfig) {
	server, channels, requests, err := ssh.NewServerConn(connection, config)
	if err != nil {
		connection.Close()
		return
	}
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for incoming := range channels {
		if incoming.ChannelType() != "session" {
			incoming.Reject(ssh.Prohibited, "only sessions")
			continue
		}
		channel, requests, err := incoming.Accept()
		if err != nil {
			continue
		}
		go machine.session(channel, requests)
	}
}

func (machine *Machine) session(channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()
	for request := range requests {
		if request.Type != "exec" {
			request.Reply(false, nil)
			continue
		}
		var payload struct{ Command string }
		if ssh.Unmarshal(request.Payload, &payload) != nil {
			request.Reply(false, nil)
			continue
		}
		request.Reply(true, nil)
		machine.mu.Lock()
		machine.Commands = append(machine.Commands, payload.Command)
		machine.mu.Unlock()
		command := exec.Command("/bin/sh", "-c", payload.Command)
		command.Dir = machine.Directory
		command.Stdout = channel
		command.Stderr = channel.Stderr()
		// Like sshd, do not wait for the client's stdin to end: a client on
		// a terminal never closes it.
		stdin, err := command.StdinPipe()
		if err == nil {
			go func() { io.Copy(stdin, channel); stdin.Close() }()
			err = command.Run()
		}
		status := uint32(0)
		if err != nil {
			status = 255
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				if wait, ok := exit.Sys().(syscall.WaitStatus); ok {
					status = uint32(wait.ExitStatus())
				}
			}
		}
		io.Copy(io.Discard, io.LimitReader(channel, 0))
		channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
		return
	}
}
