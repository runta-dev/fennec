package board

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

var testHandle = strings.Repeat("h", 60)

type sentPush struct {
	Handle string
	Notification
}

func recordPushes(t *testing.T, fail map[string]error) *[]sentPush {
	t.Helper()
	var mu sync.Mutex
	sent := []sentPush{}
	previous := PushSend
	PushSend = func(_ context.Context, handle string, n Notification) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, sentPush{handle, n})
		return fail[handle]
	}
	t.Cleanup(func() { PushSend = previous })
	return &sent
}

func TestPushDevicesAreKeptPerPhoneAndListedWithoutHandles(t *testing.T) {
	store := Store{Home: t.TempDir()}
	if err := store.RegisterPushDevice("phone-a", testHandle, "iPhone"); err != nil {
		t.Fatal(err)
	}
	if err := store.RegisterPushDevice("phone-a", testHandle+"x", "iPhone"); err != nil {
		t.Fatal(err)
	}
	if err := store.RegisterPushDevice("phone-b", testHandle, ""); err != nil {
		t.Fatal(err)
	}
	if got := store.pushDevices(); len(got) != 2 || got[1].Handle != testHandle+"x" {
		t.Fatalf("devices %+v", got)
	}
	for _, d := range store.PushDeviceNames() {
		if d.Handle != "" {
			t.Fatal("list showed a handle")
		}
	}
	if info, err := os.Stat(store.pushPath()); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v, %v", info, err)
	}
	for _, bad := range [][2]string{{"", testHandle}, {"a/b", testHandle}, {"phone", "short"}, {"phone", strings.Repeat("h", 59) + "+"}} {
		if err := store.RegisterPushDevice(bad[0], bad[1], ""); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted %q", bad)
		}
	}
	if err := store.RemovePushDevice("phone-a"); err != nil || len(store.pushDevices()) != 1 {
		t.Fatalf("remove: %v %+v", err, store.pushDevices())
	}
}

func TestPushDevicesStayOffTheReplicatedBoard(t *testing.T) {
	if validObject("push-devices.json") {
		t.Fatal("push handles would replicate to the Mac")
	}
}

func TestMacWaitPushesOnceWhenTheWaitStarts(t *testing.T) {
	store, p, r := runningRequest(t)
	if err := store.RegisterPushDevice("phone", testHandle, "iPhone"); err != nil {
		t.Fatal(err)
	}
	sent := recordPushes(t, nil)
	for range 2 {
		if _, err := store.SetMacWait("calm-fox", testMac, "Jordans-MacBook-Pro", true); err != nil {
			t.Fatal(err)
		}
	}
	if len(*sent) != 1 {
		t.Fatalf("pushed %d times, want once: %+v", len(*sent), *sent)
	}
	got := (*sent)[0]
	if got.Handle != testHandle || got.Title != "Waiting for Jordans-MacBook-Pro" || got.Project != p.ID || got.Number != r.Number {
		t.Fatalf("push %+v", got)
	}
	if !strings.Contains(got.Body, "Tag threads") || !strings.Contains(got.Body, "continues automatically") {
		t.Fatalf("body %q", got.Body)
	}
	if _, err := store.SetMacWait("calm-fox", testMac, "Jordans-MacBook-Pro", false); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 {
		t.Fatal("the Mac coming back pushed")
	}
	// A new wait after the Mac came back is a new episode.
	if _, err := store.SetMacWait("calm-fox", testMac, "Jordans-MacBook-Pro", true); err != nil || len(*sent) != 2 {
		t.Fatalf("second episode: %v, %d", err, len(*sent))
	}
}

func TestMacWaitPushIsInThePersonsLanguageAndNamesTheRequest(t *testing.T) {
	store, p, _ := runningRequest(t)
	r, _ := store.CreateRequest(p.ID, "me", "等 Mac 时推送提醒", "")
	if _, err := store.Reconcile(p.ID, r.Number, "green-leaf", "live"); err != nil {
		t.Fatal(err)
	}
	store.RegisterPushDevice("phone", testHandle, "")
	sent := recordPushes(t, nil)
	if _, err := store.SetMacWait("green-leaf", testMac, "Jordans-MacBook-Pro", true); err != nil {
		t.Fatal(err)
	}
	got := (*sent)[0]
	if got.Title != "在等 Jordans-MacBook-Pro" || !strings.HasPrefix(got.Body, p.Key+"-") || !strings.Contains(got.Body, "等 Mac 时推送提醒") || !strings.Contains(got.Body, "自动继续") {
		t.Fatalf("push %+v", got)
	}
}

func TestPushFailuresNeverBlockTheWaitAndGonePhonesAreForgotten(t *testing.T) {
	store, _, _ := runningRequest(t)
	store.RegisterPushDevice("old", testHandle, "")
	store.RegisterPushDevice("flaky", testHandle+"f", "")
	sent := recordPushes(t, map[string]error{testHandle: errPushGone, testHandle + "f": errors.New("offline")})
	got, err := store.SetMacWait("calm-fox", testMac, "Mac", true)
	if err != nil || got.MacWait == nil {
		t.Fatalf("a failed push broke the wait: %v", err)
	}
	if len(*sent) != 2 {
		t.Fatalf("sent %d", len(*sent))
	}
	left := store.pushDevices()
	if len(left) != 1 || left[0].Device != "flaky" {
		t.Fatalf("devices after gone: %+v", left)
	}
}

func TestPushDeviceHTTPRoutes(t *testing.T) {
	store := Store{Home: t.TempDir()}
	call := func(method, path, body string) int {
		w := httptest.NewRecorder()
		store.Handler().ServeHTTP(w, httptest.NewRequest(method, "http://board.fennec"+path, strings.NewReader(body)))
		return w.Code
	}
	if code := call("POST", "/v1/push/devices", `{"device":"phone","handle":"`+testHandle+`","name":"iPhone"}`); code != 200 {
		t.Fatal(code)
	}
	if code := call("POST", "/v1/push/devices", `{"device":"phone","handle":"x"}`); code < 400 {
		t.Fatal("accepted a bad handle", code)
	}
	w := httptest.NewRecorder()
	store.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://board.fennec/v1/push/devices", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), testHandle) || !strings.Contains(w.Body.String(), "iPhone") {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}
	if code := call("DELETE", "/v1/push/devices/phone", ""); code != 200 || len(store.pushDevices()) != 0 {
		t.Fatal("delete", code)
	}
}

func TestPushSendTellsGoneFromRateLimitedAtTheWorker(t *testing.T) {
	status := map[string]int{"gone": http.StatusGone, "busy": http.StatusTooManyRequests, "fine": http.StatusOK}
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Handle string }
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(status[strings.TrimRight(body.Handle, "h")])
	}))
	defer worker.Close()
	t.Setenv("FENNEC_PUSH_URL", worker.URL)
	store := Store{Home: t.TempDir()}
	for _, name := range []string{"gone", "busy", "fine"} {
		if err := store.RegisterPushDevice(name, name+testHandle, ""); err != nil {
			t.Fatal(err)
		}
	}
	err := store.Notify(Notification{Title: "t", Body: "b"})
	if err == nil || !strings.Contains(err.Error(), "rate limited") || errors.Is(err, errPushGone) {
		t.Fatalf("Notify error = %v, want only the rate limit", err)
	}
	var left []string
	for _, d := range store.pushDevices() {
		left = append(left, d.Device)
	}
	if strings.Join(left, ",") != "fine,busy" {
		t.Fatalf("devices left %v: a rate-limited phone must stay, a gone one must not", left)
	}
}

func TestSignOutRemovesOnlyThatPhone(t *testing.T) {
	store := Store{Home: t.TempDir()}
	store.RegisterPushDevice("ios-a", testHandle, "Jordan's iPhone")
	store.RegisterPushDevice("ios-b", testHandle+"b", "iPad")
	if err := store.RemovePushDevice("ios-a"); err != nil {
		t.Fatal(err)
	}
	if err := store.RemovePushDevice("ios-a"); err != nil {
		t.Fatal("removing twice must succeed: sign-out retries are harmless", err)
	}
	left := store.pushDevices()
	if len(left) != 1 || left[0].Device != "ios-b" {
		t.Fatalf("left %+v", left)
	}
	sent := recordPushes(t, nil)
	store.Notify(Notification{Title: "t", Body: "b"})
	if len(*sent) != 1 || (*sent)[0].Handle != testHandle+"b" {
		t.Fatalf("a signed-out phone was notified: %+v", *sent)
	}
}
