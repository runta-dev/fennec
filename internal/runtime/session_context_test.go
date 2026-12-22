package runtime

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestSessionContextOnlyReportsLocations(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".fen", "green-hill")
	t.Setenv("FENNEC_SESSION_DIR", dir)
	t.Setenv("FENNEC_MAC_DEVICE", "")
	writeFixture(t, filepath.Join(home, ".local/fennec/launches/green-hill.json"), `{"id":"green-hill","device":"1234abcd","local_directory":"/Users/me/My Project","arguments":["private input"]}`, time.Time{})
	writeFixture(t, filepath.Join(home, ".ssh/fennec/1234abcd.conf"), "Host desk-mac fennec-device-1234abcd\n  HostName private\n", time.Time{})
	workers := filepath.Join(home, ".config/fennec/tailnet-computers.json")
	writeFixture(t, workers, `[{"alias":"linux","host":"private"},{"alias":"builder","primary":true,"check_url":"private"}]`, time.Time{})
	writeFixture(t, filepath.Join(home, ".config/fennec/tailnet-this-mac.json"), `{"work":true}`, time.Time{})
	check := func(want map[string]any) {
		t.Helper()
		var buf bytes.Buffer
		if err := WriteSessionContext(home, &buf); err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("unexpected context %s: %v", &buf, err)
		}
	}
	check(map[string]any{"session": "green-hill", "cloud_directory": dir, "mac_directory": "/Users/me/My Project", "mac_ssh_alias": "desk-mac", "workers": []any{"linux", "builder"}, "primary_worker": "builder", "mac_as_worker": true})
	// The app-server uses the thread cwd. A different session must not inherit
	// the other Mac's alias or stale worker information.
	t.Setenv("FENNEC_SESSION_DIR", "")
	other := filepath.Join(home, ".fen", "blue-hill")
	if err := os.MkdirAll(filepath.Join(other, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(other, "sub"))
	saveChatGPTPaths(home, map[string]string{other: "/Users/me/Other"})
	writeFixture(t, workers, `[]`, time.Time{})
	check(map[string]any{"session": "blue-hill", "cloud_directory": other, "mac_directory": "/Users/me/Other", "workers": []any{}, "mac_as_worker": true})
}
