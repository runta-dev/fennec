package agentservice

import (
	"encoding/json"
	"fennec/internal/transcript"
	"time"
)

type SessionParams struct {
	Backend           string   `json:"backend,omitempty"`
	ExpectedRuntimeID string   `json:"expected_runtime_id,omitempty"`
	SessionID         string   `json:"session_id,omitempty"`
	Agent             string   `json:"agent,omitempty"`
	Directory         string   `json:"directory,omitempty"`
	Address           string   `json:"address,omitempty"`
	Text              string   `json:"text,omitempty"`
	Arguments         []string `json:"arguments,omitempty"`
}

type AttachParams struct {
	SessionParams
	After uint64 `json:"after"`
}

type SessionEvent struct {
	Sequence uint64          `json:"seq"`
	Time     time.Time       `json:"time"`
	Kind     string          `json:"kind"`
	Data     json.RawMessage `json:"data"`
}

type SessionNotification struct {
	SessionID string       `json:"session_id"`
	Workspace string       `json:"workspace"`
	Event     SessionEvent `json:"event"`
}

type TurnItem struct {
	Turn   string           `json:"turn"`
	ItemID string           `json:"item_id,omitempty"`
	State  string           `json:"state,omitempty"`
	Delta  bool             `json:"delta,omitempty"`
	Item   *transcript.Item `json:"item,omitempty"`
}

type PendingRequest struct {
	ID         string          `json:"id"`
	Session    string          `json:"session"`
	Turn       string          `json:"turn,omitempty"`
	Item       string          `json:"item,omitempty"`
	Generation string          `json:"generation"`
	Owner      string          `json:"owner"`
	Epoch      uint64          `json:"epoch"`
	Method     string          `json:"method"`
	Params     json.RawMessage `json:"params"`
	Created    time.Time       `json:"created"`
	Deadline   time.Time       `json:"deadline"`
	State      string          `json:"state"`
	Decision   string          `json:"decision,omitempty"`
	Choices    []string        `json:"choices"`
}

type Operation struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
	State       string `json:"state"`
}

type AttachResult struct {
	Session
	After   uint64           `json:"after"`
	Cursor  uint64           `json:"cursor"`
	Turn    string           `json:"turn,omitempty"`
	Pending []PendingRequest `json:"pending"`
}
