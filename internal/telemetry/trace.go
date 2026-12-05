package telemetry

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Trace struct {
	ProjectID string `json:"project_id,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	RunID     string `json:"run_id,omitempty"`
	SentAt    int64  `json:"sent_at_ms,omitempty"`
}

func SessionFields(identity string) Fields {
	digest := sha256.Sum256([]byte("fennec-terminal:" + identity))
	digest[6] = (digest[6] & 0x0f) | 0x40
	digest[8] = (digest[8] & 0x3f) | 0x80
	return Fields{"message_kind": "session", "run_id": fmt.Sprintf("%x-%x-%x-%x-%x", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])}
}

func NewTrace(project string) Trace {
	if !validID(project) {
		project = newID()
	}
	return Trace{ProjectID: project, MessageID: newID(), SentAt: time.Now().UnixMilli()}
}

func (trace Trace) StartRun() Trace {
	trace.RunID = newID()
	return trace
}

// RunFor is the trace with a run ID that stands for one agent session on a
// thread (FEN-1028): every reply of that session shares it, so clients report
// one received reply per run. The ID is a hash, never the session name.
func (trace Trace) RunFor(session string) Trace {
	if session == "" {
		return trace.StartRun()
	}
	digest := sha256.Sum256([]byte("fennec-thread-run:" + session))
	digest[6] = (digest[6] & 0x0f) | 0x40
	digest[8] = (digest[8] & 0x3f) | 0x80
	trace.RunID = fmt.Sprintf("%x-%x-%x-%x-%x", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
	return trace
}

func (trace Trace) Fields() Fields {
	fields := Fields{}
	for key, value := range map[string]string{"project_id": trace.ProjectID, "message_id": trace.MessageID, "run_id": trace.RunID} {
		if validID(value) {
			fields[key] = value
		}
	}
	return fields
}

func (trace Trace) Record(event string, started time.Time, err error) {
	if !validID(trace.MessageID) {
		return
	}
	fields := trace.Fields()
	Lifecycle(event, started, err, fields)
}

func Lifecycle(event string, started time.Time, err error, fields Fields) {
	if fields == nil {
		fields = Fields{}
	}
	fields["duration_ms"] = max(0, time.Since(started).Milliseconds())
	fields["outcome"] = "ok"
	if err != nil {
		fields["outcome"], fields["error"] = "failed", ErrorKind(err)
		if kind := ErrorKind(err); kind == "timeout" || kind == "canceled" {
			fields["outcome"] = kind
		}
	}
	saveHealth(event, fields)
	Record(event, fields)
}

func Service(ctx context.Context) func() {
	started := time.Now()
	Lifecycle("queue_service", started, nil, Fields{"step": "starting"})
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				Lifecycle("queue_service", started, nil, Fields{"step": "health"})
			}
		}
	}()
	return func() { Lifecycle("queue_service", started, ctx.Err(), Fields{"step": "stopped"}) }
}

type CloudPreferences struct {
	Enabled  bool   `json:"enabled"`
	UserID   string `json:"user_id,omitempty"`
	Env      string `json:"env,omitempty"`
	SourceID string `json:"source_id,omitempty"`
}

type cloudState struct {
	CloudPreferences
	Generation string                      `json:"generation"`
	Sources    map[string]CloudPreferences `json:"sources"`
}

func Preferences() CloudPreferences {
	global.mu.Lock()
	defer global.mu.Unlock()
	home, user, env := global.opts.Home, global.user, global.env
	if env == "" {
		if global.opts.Env != "" {
			env = EnvFromAPI(global.opts.Env)
		} else {
			env = settingsEnv(home)
		}
	}
	path := filepath.Join(home, ".config/fennec/telemetry-preference-id")
	raw, _ := os.ReadFile(path)
	source := strings.TrimSpace(string(raw))
	if !validID(source) && home != "" {
		source = newID()
		if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.WriteFile(path, []byte(source), 0600) != nil {
			source = ""
		}
	}
	return CloudPreferences{Enabled: SettingEnabled(home), UserID: user, Env: env, SourceID: source}
}

func SaveCloudPreferences(home string, prefs CloudPreferences) error {
	if !accountID.MatchString(prefs.UserID) {
		prefs.UserID = ""
	}
	if prefs.Env != "" {
		prefs.Env = EnvFromAPI(prefs.Env)
	}
	path := filepath.Join(home, ".config/fennec/telemetry-cloud.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	state := cloudPreferences(home)
	previousEnabled, previousUser, previousEnv := state.Enabled, state.UserID, state.Env
	if state.Sources == nil {
		state.Sources = map[string]CloudPreferences{}
	}
	if !validID(prefs.SourceID) {
		prefs.SourceID = ""
	}
	if previous, exists := state.Sources[prefs.SourceID]; exists && previous == prefs {
		return nil
	}
	if len(state.Sources) >= 64 {
		if _, exists := state.Sources[prefs.SourceID]; !exists {
			return fmt.Errorf("too many telemetry preference sources")
		}
	}
	state.Sources[prefs.SourceID] = prefs
	state.CloudPreferences = prefs
	state.Enabled = true
	for _, source := range state.Sources {
		state.Enabled = state.Enabled && source.Enabled
	}
	if state.Generation == "" || state.Enabled != previousEnabled || state.UserID != previousUser || state.Env != previousEnv {
		state.Generation = newID()
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".telemetry-cloud-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(raw); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func cloudPreferences(home string) cloudState {
	var prefs cloudState
	raw, err := os.ReadFile(filepath.Join(home, ".config/fennec/telemetry-cloud.json"))
	if err != nil || json.Unmarshal(raw, &prefs) != nil {
		return cloudState{}
	}
	if !accountID.MatchString(prefs.UserID) {
		prefs.UserID = ""
	}
	if prefs.Env != "" {
		prefs.Env = EnvFromAPI(prefs.Env)
	}
	return prefs
}
