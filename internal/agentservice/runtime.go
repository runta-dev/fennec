package agentservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fennec/internal/servicescope"
	"time"
)

type RuntimeKey struct {
	User               string `json:"user"`
	Workspace          string `json:"workspace"`
	Harness            string `json:"harness"`
	Executable         string `json:"executable"`
	Credential         string `json:"credential"`
	CredentialRevision uint64 `json:"credential_revision"`
	Config             string `json:"config"`
	Sandbox            string `json:"sandbox"`
	PrincipalEpoch     uint64 `json:"principal_epoch"`
}

func Fingerprint(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func (service Service) CredentialReference(id string) string {
	value, _ := Fingerprint([]string{service.Scope.User, service.Scope.Workspace, id})
	return value
}

type Provenance struct {
	Key           RuntimeKey `json:"key"`
	Profile       Profile    `json:"profile"`
	ResumeNative  string     `json:"resume_native,omitempty"`
	Prepared      time.Time  `json:"prepared"`
	Source        string     `json:"source"`
	SandboxLocked bool       `json:"sandbox_locked"`
}

type Session struct {
	ID        string      `json:"id"`
	Workspace string      `json:"workspace"`
	Harness   string      `json:"harness"`
	Owner     string      `json:"owner"`
	State     string      `json:"state"`
	Created   time.Time   `json:"created"`
	NativeID  string      `json:"native_id,omitempty"`
	Error     string      `json:"error,omitempty"`
	Origin    *Provenance `json:"origin,omitempty"`
	Runtime   *Provenance `json:"runtime,omitempty"`
}

type SessionStore interface {
	LoadSession(context.Context, servicescope.Scope, string) (Session, error)
	UpdateSession(context.Context, servicescope.Scope, string, func(*Session) error) error
}

type Capabilities struct {
	Resume        bool `json:"resume"`
	InterruptTurn bool `json:"interrupt_turn"`
	UnloadRuntime bool `json:"unload_runtime"`
	Archive       bool `json:"archive"`
	Delete        bool `json:"delete"`
	Multiplex     bool `json:"multiplex"`
}

func AdapterCapabilities(id string) Capabilities {
	return Capabilities{Resume: true, InterruptTurn: id == "codex" || id == "codex-desktop" || id == "opencode", UnloadRuntime: true}
}

type RuntimeHost interface {
	Compatibility() RuntimeKey
	Capabilities() Capabilities
	Send(session, text string) error
	Interrupt(session, turn string) error
	Unload(session string) error
}

type SessionLifecycle interface {
	Archive(context.Context, servicescope.Scope, string) error
	Delete(context.Context, servicescope.Scope, string) error
}
