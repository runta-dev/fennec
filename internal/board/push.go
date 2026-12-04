package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Phones that get Fennec notifications (FEN-830). Fennec for iPhone trades
// its APNs device token for an opaque handle at the Fennec Worker
// (website/deploy/push.js) and registers the handle here; to notify, the
// board posts the handle and the text back to the Worker, which holds the
// APNs key. The file stays on this computer: it is not a replicated board
// object, so the Mac never gets it.
type PushDevice struct {
	Device string    `json:"device"`
	Handle string    `json:"handle"`
	Name   string    `json:"name,omitempty"`
	Added  time.Time `json:"added"`
}

const maxPushDevices = 10

var (
	pushDeviceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	pushHandle   = regexp.MustCompile(`^[A-Za-z0-9_-]{40,600}$`)
)

// PushURL is the Worker route that sends a notification. It is the Worker's
// workers.dev address, not fennec.runta.com: the runta.com zone has
// Authenticated Origin Pulls on, so a Worker served there presents
// Cloudflare's origin-pull client certificate to APNs, which drops the
// handshake (Cloudflare 520; FEN-849, see website/deploy/push.js). All hosts
// share PUSH_SEAL_KEY, so handles the phone registered at fennec.runta.com
// open here.
func PushURL() string {
	if custom := strings.TrimSpace(os.Getenv("FENNEC_PUSH_URL")); custom != "" {
		return custom
	}
	return "https://fennec-website.runta-inc.workers.dev/api/push/send"
}

func (s Store) pushPath() string { return filepath.Join(s.root(), "push-devices.json") }

func (s Store) pushDevices() []PushDevice {
	var list []PushDevice
	data, err := os.ReadFile(s.pushPath())
	if err == nil {
		_ = json.Unmarshal(data, &list)
	}
	return list
}

func (s Store) writePushDevices(list []PushDevice) error {
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.root(), 0o700); err != nil {
		return err
	}
	tmp := s.pushPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.pushPath())
}

// RegisterPushDevice adds or replaces the handle of one phone.
func (s Store) RegisterPushDevice(device, handle, name string) error {
	if !pushDeviceID.MatchString(device) || !pushHandle.MatchString(handle) || (name != "" && !validText(name, 80)) {
		return ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	list := []PushDevice{{Device: device, Handle: handle, Name: name, Added: s.now()}}
	for _, d := range s.pushDevices() {
		if d.Device != device && len(list) < maxPushDevices {
			list = append(list, d)
		}
	}
	if err = s.writePushDevices(list); err != nil {
		return err
	}
	if s.Role == "cloud" {
		_ = s.recordIOSUsage()
	}
	return nil
}

// RemovePushDevice stops notifications to one phone (sign out, switched off).
func (s Store) RemovePushDevice(device string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return s.dropPushDevice(device, "")
}

func (s Store) dropPushDevice(device, handle string) error {
	list := s.pushDevices()
	if s.Role == "cloud" && len(list) != 0 {
		_ = s.recordIOSUsage()
	}
	kept := list[:0]
	for _, d := range list {
		if d.Device != device || (handle != "" && d.Handle != handle) {
			kept = append(kept, d)
		}
	}
	return s.writePushDevices(kept)
}

// PushDeviceNames lists the registered phones without their handles.
func (s Store) PushDeviceNames() []PushDevice {
	list := s.pushDevices()
	for i := range list {
		list[i].Handle = ""
	}
	return list
}

// Notification is one phone notification; Project and Number name the
// thread it opens.
type Notification struct {
	Title   string `json:"title"`
	Body    string `json:"body"`
	Project string `json:"project,omitempty"`
	Number  int    `json:"number,omitempty"`
}

// errPushGone: the Worker says the phone is gone for good.
var errPushGone = errors.New("push device gone")

// PushSend posts one notification for a handle; tests replace it.
var PushSend = func(ctx context.Context, handle string, n Notification) error {
	body, err := json.Marshal(struct {
		Handle string `json:"handle"`
		Notification
	}{handle, n})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, PushURL(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusGone:
		return errPushGone
	case response.StatusCode == http.StatusTooManyRequests:
		// The Worker's per-phone limit (FEN-849): this one is dropped, the
		// phone stays registered for the next.
		return errors.New("push: rate limited")
	case response.StatusCode >= 300:
		return errors.New("push: " + response.Status)
	}
	return nil
}

// Notify sends n to every registered phone, best effort: a phone the Worker
// reports gone is forgotten; other failures are returned joined.
func (s Store) Notify(n Notification) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var failures []error
	for _, d := range s.pushDevices() {
		err := PushSend(ctx, d.Handle, n)
		if errors.Is(err, errPushGone) {
			if unlock, lockErr := s.lock(); lockErr == nil {
				_ = s.dropPushDevice(d.Device, d.Handle)
				unlock()
			}
			continue
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
