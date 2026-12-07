package fenbase

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

type Client struct {
	conn      *websocket.Conn
	Workspace string
	write     sync.Mutex
	mu        sync.Mutex
	pending   map[string]chan Message
	events    chan Message
	done      chan struct{}
	next      atomic.Uint64
}

func Dial(ctx context.Context, uri ConnectionURI) (*Client, error) {
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, uri.Endpoint, nil)
	if err != nil {
		return nil, errors.New("connection failed")
	}
	conn.SetReadLimit(12 << 20)
	conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	first := "n=" + strings.ReplaceAll(strings.ReplaceAll(uri.Username, "=", "=3D"), ",", "=2C") + ",r=" + randomToken()
	if err = conn.WriteJSON(Message{Version: 1, Type: "auth.begin", Data: payload(map[string]string{"username": uri.Username, "workspace": uri.Workspace, "first": first})}); err != nil {
		conn.Close()
		return nil, err
	}
	var response Message
	if err = conn.ReadJSON(&response); err != nil || response.Type != "auth.challenge" {
		conn.Close()
		return nil, errors.New("authentication failed")
	}
	var challenge struct {
		Server string `json:"server"`
	}
	if json.Unmarshal(response.Data, &challenge) != nil {
		conn.Close()
		return nil, errors.New("invalid challenge")
	}
	final, expected, err := clientProof(uri.Password, first, challenge.Server)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if err = conn.WriteJSON(Message{Version: 1, Type: "auth.final", Data: payload(map[string]string{"final": final})}); err != nil {
		conn.Close()
		return nil, err
	}
	if err = conn.ReadJSON(&response); err != nil || response.Type != "auth.ok" {
		conn.Close()
		return nil, errors.New("authentication failed")
	}
	var signature struct {
		Server string `json:"server"`
	}
	json.Unmarshal(response.Data, &signature)
	if subtle.ConstantTimeCompare([]byte(signature.Server), []byte(expected)) != 1 {
		conn.Close()
		return nil, errors.New("server authentication failed")
	}
	conn.SetReadDeadline(time.Time{})
	client := &Client{conn: conn, Workspace: response.Workspace, pending: map[string]chan Message{}, events: make(chan Message, 128), done: make(chan struct{})}
	go client.read()
	return client, nil
}

func (client *Client) read() {
	defer close(client.done)
	defer close(client.events)
	for {
		var message Message
		if client.conn.ReadJSON(&message) != nil {
			return
		}
		if message.ID != "" {
			client.mu.Lock()
			reply := client.pending[message.ID]
			client.mu.Unlock()
			if reply != nil {
				select {
				case reply <- message:
				default:
					client.conn.Close()
					return
				}
			}
		} else {
			select {
			case client.events <- message:
			default:
				client.conn.Close()
				return
			}
		}
	}
}

func (client *Client) Close() error           { return client.conn.Close() }
func (client *Client) Events() <-chan Message { return client.events }
func (client *Client) Call(ctx context.Context, operation, session string, input, output any) error {
	id := fmt.Sprint(client.next.Add(1))
	reply := make(chan Message, 1)
	client.mu.Lock()
	client.pending[id] = reply
	client.mu.Unlock()
	defer func() { client.mu.Lock(); delete(client.pending, id); client.mu.Unlock() }()
	client.write.Lock()
	client.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	err := client.conn.WriteJSON(Message{Version: 1, ID: id, Type: operation, Workspace: client.Workspace, Session: session, Data: payload(input)})
	client.write.Unlock()
	if err != nil {
		return err
	}
	select {
	case message := <-reply:
		if message.Error != "" {
			return errors.New(message.Error)
		}
		if output != nil {
			return json.Unmarshal(message.Data, output)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-client.done:
		return errors.New("connection closed; mutation outcome may be unknown")
	}
}
