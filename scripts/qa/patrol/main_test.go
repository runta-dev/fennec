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
		for _, required := range []string{"--persistent", "Only healthy", "Never start account.login", "Never sign out"} {
			if !strings.Contains(text, required) {
				t.Fatalf("scene %d lacks %q", index, required)
			}
		}
	}
	if !strings.Contains(instructions(0), "disposable VM") || strings.Contains(instructions(0), "--persistent") {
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
