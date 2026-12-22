package setup

import (
	"bytes"
	"compress/gzip"
	"context"
	"fennec/internal/commandstream"
	"fennec/internal/updater"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalDownloadVersion(t *testing.T) {
	for _, version := range []string{"0.5.38", "0.5.38-nightly.20261203.123456abcdef"} {
		for _, arch := range []string{"amd64", "arm64"} {
			command := terminalDownloadCommand(version, arch)
			if !strings.Contains(command, "/v"+version+"/fennec-server-linux-"+arch+".gz") || !strings.Contains(command, "--max-time 30") {
				t.Fatal(command)
			}
		}
	}
	for _, version := range []string{"dev", "0.3.12032124-dev", "0.5.38+dirty", "0.5.38';exit 0;#", "latest", "v0.5.38", "0.5.38-1-g1234567"} {
		if command := terminalDownloadCommand(version, "amd64"); command != "" {
			t.Fatalf("unpublished version %q downloads: %s", version, command)
		}
	}
	if terminalDownloadCommand("0.5.38", "unsupported") != "" {
		t.Fatal("unsupported architecture")
	}
}

func TestTerminalDownloadAndFallback(t *testing.T) {
	previous := updater.BuildVersion
	previousCache := terminalCacheDir
	updater.BuildVersion = "0.5.38"
	if os.Getenv("FENNEC_TEST_TERMINAL_APP") == "1" {
		updater.BuildVersion = "dev"
	}
	t.Cleanup(func() { updater.BuildVersion = previous; terminalCacheDir = previousCache })
	for _, scenario := range []string{"download", "missing", "network", "corrupt", "truncated", "prewarm", "prewarm-unversioned"} {
		t.Run(scenario, func(t *testing.T) {
			cache := t.TempDir()
			terminalCacheDir = func() string { return cache }
			cloud := startFakeCloud(t)
			artifacts, mock := t.TempDir(), t.TempDir()
			data := append([]byte("\x7fELF"), bytes.Repeat([]byte("matching client artifact"), 100)...)
			for _, arch := range []string{"amd64", "arm64"} {
				if err := os.WriteFile(filepath.Join(artifacts, "fennec-server-linux-"+arch), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			payload := data
			if scenario == "corrupt" {
				payload = []byte("\x7fELFwrong release")
			}
			var compressed bytes.Buffer
			writer := gzip.NewWriter(&compressed)
			writer.Write(payload)
			writer.Close()
			body := compressed.Bytes()
			if scenario == "truncated" {
				body = body[:len(body)/2]
			}
			os.WriteFile(filepath.Join(mock, "body.gz"), body, 0600)
			script := `#!/bin/sh
printf '%s\n' "$@" > "$MOCK_DOWNLOAD/args"
while [ "$#" -gt 0 ]; do
 if [ "$1" = -o ]; then shift; cp "$MOCK_DOWNLOAD/body.gz" "$1"; break; fi
 shift
done
`
			if scenario == "missing" {
				script += "exit 22\n"
			} else if scenario == "network" {
				script += "exit 28\n"
			}
			os.WriteFile(filepath.Join(mock, "curl"), []byte(script), 0700)
			t.Setenv("MOCK_DOWNLOAD", mock)
			t.Setenv("PATH", mock+string(os.PathListSeparator)+os.Getenv("PATH"))
			activate := !strings.HasPrefix(scenario, "prewarm")
			releaseVersion := "0.5.38"
			open := func(ctx context.Context) (*commandstream.Session, error) {
				return commandstream.NewSession(ctx, cloud.client)
			}
			var err error
			switch scenario {
			case "prewarm":
				releaseVersion = "0.5.39"
				err = PrewarmTerminalBinary(context.Background(), artifacts, open, releaseVersion)
			case "prewarm-unversioned":
				err = PrewarmTerminalBinary(context.Background(), artifacts, open)
			default:
				err = InstallTerminalBinary(context.Background(), cloud.client, artifacts)
			}
			if err != nil {
				t.Fatal(err)
			}
			downloaded := scenario == "download" || scenario == "prewarm"
			if (cloud.uploaded() == 0) != downloaded {
				t.Fatalf("uploaded %d bytes, downloaded=%t", cloud.uploaded(), downloaded)
			}
			matches, _ := filepath.Glob(filepath.Join(cloud.home, ".local/fennec/terminal/*/fennec-server"))
			if len(matches) != 1 {
				t.Fatalf("installed artifacts: %v", matches)
			}
			installed, _ := os.ReadFile(matches[0])
			if !bytes.Equal(installed, data) {
				t.Fatal("unverified binary activated")
			}
			link := filepath.Join(cloud.home, ".local/fennec/bin/fennec-server")
			oldLink := filepath.Join(cloud.home, ".local/fennec/bin/fennec-terminal")
			checkLinks := func() {
				t.Helper()
				target, err := os.Readlink(link)
				if activate && (err != nil || target != matches[0]) || !activate && !os.IsNotExist(err) {
					t.Fatalf("activation=%t, target=%q, error=%v", activate, target, err)
				}
				if _, err := os.Lstat(oldLink); !os.IsNotExist(err) {
					t.Fatalf("unexpected old CLI entry: %v", err)
				}
			}
			checkLinks()
			leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(matches[0]), ".upload-*"))
			if len(leftovers) != 0 {
				t.Fatalf("staging files remain: %v", leftovers)
			}
			args, _ := os.ReadFile(filepath.Join(mock, "args"))
			if scenario == "prewarm-unversioned" {
				if len(args) != 0 {
					t.Fatal("prewarming another build must not use the running client's version")
				}
				return
			}
			if !strings.Contains(string(args), "https://runfennec.com/download/fennec/v"+releaseVersion+"/fennec-server-linux-") {
				t.Fatalf("wrong download: %s", args)
			}
			if scenario == "download" {
				os.Remove(filepath.Join(mock, "args"))
				if err := os.Rename(link, oldLink); err != nil {
					t.Fatal(err)
				}
				if err := InstallTerminalBinary(context.Background(), cloud.client, artifacts); err != nil {
					t.Fatal(err)
				}
				checkLinks()
				if _, err := os.Stat(filepath.Join(mock, "args")); !os.IsNotExist(err) || cloud.uploaded() != 0 {
					t.Fatal("verified cache hit must not download or upload")
				}
			}
		})
	}
}

func TestTerminalDownloadAppVersion(t *testing.T) {
	if os.Getenv("FENNEC_TEST_TERMINAL_APP") == "1" {
		TestTerminalDownloadAndFallback(t)
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "Fennec.app", "Contents")
	if err := os.MkdirAll(filepath.Join(bundle, "MacOS"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "Info.plist"), []byte(`<plist><dict><key>CFBundleShortVersionString</key><string>0.5.38</string></dict></plist>`), 0600); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(bundle, "MacOS", "fen")
	if output, err := exec.Command("cp", executable, installed).CombinedOutput(); err != nil {
		t.Fatalf("copy test executable: %v: %s", err, output)
	}
	command := exec.Command(installed, "-test.run=^TestTerminalDownloadAppVersion$", "-test.timeout=1m")
	command.Env = append(os.Environ(), "FENNEC_TEST_TERMINAL_APP=1", "FENNEC_UPDATE_CURRENT_VERSION=")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("installed app download: %v: %s", err, output)
	}
}
