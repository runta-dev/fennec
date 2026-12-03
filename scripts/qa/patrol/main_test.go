package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScenesPreserveLogin(t *testing.T) {
	for index := 1; index < len(scenes); index++ {
		text := instructions(index)
		for _, required := range []string{"--persistent", "Only healthy", "Never start account.login", "Never sign out", "independent cloud computer", "FENNEC_TEST_MODE=1"} {
			if !strings.Contains(text, required) {
				t.Fatalf("scene %d lacks %q", index, required)
			}
		}
	}
	if !strings.Contains(instructions(0), "disposable VM") || strings.Contains(instructions(0), "--persistent") || !strings.Contains(instructions(0), "independent cloud computer") {
		t.Fatal("fresh-install scene must stay isolated")
	}
}

func TestReauthIncidentSurvivesUnavailable(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, "reauth-needed")
	if err := recordAuth(state, "reauth_required"); err != nil {
		t.Fatal(err)
	}
	first, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"reauth_required", "unavailable", "reauth_required"} {
		if err := recordAuth(state, status); err != nil {
			t.Fatal(err)
		}
		current, err := os.Stat(path)
		if err != nil || !os.SameFile(first, current) {
			t.Fatal("existing incident was replaced")
		}
	}
	if err := recordAuth(state, "healthy"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("successful reauthorization did not clear incident")
	}
}

func TestHealthDoesNotAuthorizeOrLeak(t *testing.T) {
	for _, test := range []struct {
		name, status, fault, profile, want string
	}{
		{"valid", "authorized", "", `{"user_id":"private-identity"}`, "healthy"},
		{"expired", "signed_out", "session_expired", `{}`, "reauth_required"},
		{"network", "authorized", "", `{}`, "unavailable"},
		{"pending", "authorizing", "", `{}`, "unavailable"},
		{"locked-keychain", "signed_out", "credentials_unavailable", `{}`, "unavailable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fen := filepath.Join(t.TempDir(), "fen")
			script := "#!/bin/sh\ncase \"$2\" in\naccount.profile) echo '" + test.profile + "';;\naccount.status) echo '{\"status\":\"" + test.status + "\",\"error\":\"" + test.fault + "\"}';;\n*) exit 99;;\nesac\n"
			if err := os.WriteFile(fen, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if got := health(fen); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestPersistentReleaseNeverDeletesDisk(t *testing.T) {
	raw, err := os.ReadFile("../test-slot.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, fail := range []bool{false, true} {
		directory := t.TempDir()
		log := filepath.Join(directory, "tart.log")
		body := strings.Split(string(raw), "case \"${1:-}\" in")[0]
		body += "\ntart() { printf '%s\\n' \"$*\" >> \"$TART_LOG\"; "
		if fail {
			body += "return 1; "
		}
		body += "}\ncleanup_vm fennec-patrol\n"
		cmd := exec.Command("bash", "-c", body)
		cmd.Env = append(os.Environ(), "HOME="+directory, "TART_LOG="+log)
		output, err := cmd.CombinedOutput()
		if fail != (err != nil) {
			t.Fatalf("stop failure was ignored: %v: %s", err, output)
		}
		calls, err := os.ReadFile(log)
		if err != nil || string(calls) != "stop --timeout 30 fennec-patrol\n" {
			t.Fatalf("unexpected persistent cleanup: %q (%v)", calls, err)
		}
	}
}

func TestPersistentLeaseReusesDiskAndPoolSlot(t *testing.T) {
	directory := t.TempDir()
	raw, err := os.ReadFile("../test-slot.sh")
	if err != nil {
		t.Fatal(err)
	}
	mock := `#!/bin/bash
case "$1" in
list) echo fennec-base; if [ -f "$QA_DIR/disk" ]; then echo fennec-patrol; fi ;;
clone) echo clone >> "$QA_DIR/calls"; touch "$QA_DIR/disk" ;;
run) echo "$$" > "$QA_DIR/pid"; echo 'vnc://:private-test-password@127.0.0.1:5901'; exec sleep 30 ;;
ip) echo 127.0.0.1 ;;
stop) kill "$(cat "$QA_DIR/pid")" ;;
delete) echo delete >> "$QA_DIR/calls"; rm "$QA_DIR/disk" ;;
*) exit 99 ;;
esac
`
	for name, content := range map[string]string{"tart": mock, "ssh": "#!/bin/sh\nexit 0\n"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	body := strings.Split(string(raw), "case \"${1:-}\" in")[0]
	body += `
export PATH="$QA_DIR:$PATH"
cmd_acquire --holder TEST --slot vm1 --persistent
test -d "$STATE_DIR/vm1.lock"
test -d "$PERSISTENT_LOCK"
if (cmd_acquire --holder OTHER --slot vm2 --persistent); then exit 90; fi
cmd_release vm1 --holder TEST
test ! -d "$STATE_DIR/vm1.lock"
test ! -d "$PERSISTENT_LOCK"
test -f "$QA_DIR/disk"
cmd_acquire --holder TEST --slot vm2 --persistent
cmd_release vm2 --holder TEST
test -f "$QA_DIR/disk"
`
	cmd := exec.Command("bash", "-c", body)
	cmd.Env = append(os.Environ(), "HOME="+directory, "QA_DIR="+directory)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("lease lifecycle failed: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "private-test-password") {
		t.Fatal("lease output exposed VNC password")
	}
	calls, err := os.ReadFile(filepath.Join(directory, "calls"))
	if err != nil || string(calls) != "clone\n" {
		t.Fatalf("disk was not reused: %q (%v)", calls, err)
	}
}
