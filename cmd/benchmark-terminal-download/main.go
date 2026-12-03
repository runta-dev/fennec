package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/runta"
	"fennec/internal/setup"
	"fennec/internal/updater"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func request(ctx context.Context, method, address, token, key string, body any, result any) error {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("apikey", key)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("request to %s failed", req.URL.Host)
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return fmt.Errorf("%s %s: HTTP %d", method, req.URL.Path, response.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(response.Body).Decode(result)
	}
	return nil
}

func run() (result error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	accountPath := flag.String("account", filepath.Join(home, ".local/state/fennec-patrol-test/account.json"), "protected Integration test account file")
	artifacts := flag.String("artifacts", "", "directory containing exact release Linux binaries")
	version := flag.String("version", "", "published artifact version")
	installedClient := flag.String("client", "", "installed app's fen executable for isolated full preparation")
	samples := flag.Int("samples", 3, "samples per path")
	flag.Parse()
	if *artifacts == "" || *version == "" || *samples < 1 {
		return fmt.Errorf("artifacts, version and positive samples required")
	}
	if *installedClient != "" && updater.BundleVersion(filepath.Dir(filepath.Dir(filepath.Dir(*installedClient)))) != *version {
		return fmt.Errorf("installed app version does not match the benchmark version")
	}
	if err := os.Setenv("FENNEC_RUNTA_ENV", "integration"); err != nil {
		return err
	}
	var account struct{ Email, Password, ID string }
	raw, err := os.ReadFile(*accountPath)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &account); err != nil {
		return err
	}
	if account.Email != "fennec-patrol-fen686@runta.com" || account.ID != "a8d1240e-b747-43f5-90a0-7af6373ec827" {
		return fmt.Errorf("dedicated test account required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var session struct {
		AccessToken string              `json:"access_token"`
		User        struct{ ID string } `json:"user"`
	}
	err = request(ctx, "POST", "https://auth.runta.xyz/auth/v1/token?grant_type=password", "", "sb_publishable_Nr9eGltgOAIbrt_TwKfmrA_ZXHyBfHq", map[string]string{"email": account.Email, "password": account.Password}, &session)
	if err != nil {
		return err
	}
	if session.AccessToken == "" || session.User.ID != account.ID {
		return fmt.Errorf("test identity mismatch")
	}
	if err := request(ctx, "POST", "https://backend.runta.xyz/v1/auth/session", session.AccessToken, "", map[string]any{}, nil); err != nil {
		return err
	}
	var organizations struct {
		Data []struct{ ID string } `json:"data"`
	}
	if err := request(ctx, "GET", "https://backend.runta.xyz/v1/organizations", session.AccessToken, "", nil, &organizations); err != nil {
		return err
	}
	if len(organizations.Data) == 0 || organizations.Data[0].ID == "" {
		return fmt.Errorf("test organization unavailable")
	}
	keysURL := "https://backend.runta.xyz/v1/organizations/" + url.PathEscape(organizations.Data[0].ID) + "/api-keys"
	var created struct {
		Data struct {
			Key    string `json:"plaintext_key"`
			APIKey struct {
				ID string `json:"id"`
			} `json:"api_key"`
		} `json:"data"`
	}
	keyRequest := map[string]any{
		"name":       fmt.Sprintf("FEN-792 benchmark %d", time.Now().UnixNano()),
		"expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		"scopes":     []string{"identity:self:read", "org:read", "billing:read", "runtime:read", "runtime:manage", "events:read"},
	}
	if err := request(ctx, "POST", keysURL, session.AccessToken, "", keyRequest, &created); err != nil {
		return err
	}
	defer func() {
		if created.Data.APIKey.ID == "" {
			return
		}
		cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		err := request(cleanup, "DELETE", keysURL+"/"+url.PathEscape(created.Data.APIKey.ID), session.AccessToken, "", nil, nil)
		fmt.Printf("test_key_cleanup=%v\n", err)
		if err != nil && result == nil {
			result = fmt.Errorf("test key cleanup failed: %w", err)
		}
	}()
	if created.Data.Key == "" || created.Data.APIKey.ID == "" {
		return fmt.Errorf("test API key unavailable")
	}
	client := &runta.Client{Endpoint: "https://api.runta.xyz", Token: created.Data.Key}
	owner, err := client.CurrentUser(ctx)
	if err != nil {
		return err
	}
	if owner != account.ID {
		return fmt.Errorf("test API identity mismatch")
	}
	runtime, err := client.CreateIsolated(ctx, "FEN-792 download benchmark")
	if err != nil {
		return err
	}
	fmt.Printf("runtime=%s owner=%s purpose=%s version=%s time=%s\n", runtime.ID, runtime.Owner, runtime.Environment["FENNEC_PURPOSE"], *version, time.Now().Format(time.RFC3339))
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		defer stop()
		current, err := client.Get(cleanup, runtime.ID)
		if err == nil {
			err = client.DeleteOwned(cleanup, runtime.ID, runtime.Owner, current.Revision)
		}
		fmt.Printf("runtime_cleanup=%v\n", err)
		if err != nil && result == nil {
			result = fmt.Errorf("runtime cleanup failed: %w", err)
		}
	}()
	if err := client.WaitReady(ctx, runtime.ID, nil); err != nil {
		return err
	}
	directory, err := os.MkdirTemp("", "fen792-ssh-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	connection, err := client.ConnectOwned(ctx, runtime.ID, directory)
	if err != nil {
		return err
	}
	defer connection.Close()
	if err := setup.Exec(ctx, connection, `mkdir -p "$HOME/.config/fennec"; touch "$HOME/.config/fennec/test-mode"`); err != nil {
		return err
	}
	probe, err := connection.NewSession()
	if err != nil {
		return err
	}
	metadata, probeErr := probe.CombinedOutput(`uname -sm; getconf _NPROCESSORS_ONLN; sed -n '/^MemTotal:/p' /proc/meminfo`)
	probe.Close()
	fmt.Printf("guest_metadata=%q error=%v\n", metadata, probeErr)
	logger := log.Writer()
	defer log.SetOutput(logger)
	for sample := 0; sample < *samples; sample++ {
		for _, mode := range []string{"upload", "download"} {
			if err := setup.Exec(ctx, connection, `"$HOME/.local/bin/herdr-core" server stop >/dev/null 2>&1 || true
rm -rf "$HOME/.local/fennec/terminal" "$HOME/.local/share/herdr-core" "$HOME/.local/state/herdr-core"
rm -f "$HOME/.local/bin/herdr-core" "$HOME/.local/bin/hc" "$HOME/.local/fennec/bin/fennec-terminal"`); err != nil {
				return err
			}
			updater.BuildVersion = "dev"
			if mode == "download" {
				updater.BuildVersion = *version
			}
			var terminalErr, herdrErr error
			var terminalTime, herdrTime time.Duration
			var installLog bytes.Buffer
			log.SetOutput(io.MultiWriter(logger, &installLog))
			started := time.Now()
			var group sync.WaitGroup
			group.Add(2)
			go func() {
				defer group.Done()
				terminalErr = setup.InstallTerminalBinary(ctx, connection, *artifacts)
				terminalTime = time.Since(started)
			}()
			go func() {
				defer group.Done()
				herdrErr = setup.Exec(ctx, connection, setup.HerdrSetupScript)
				herdrTime = time.Since(started)
			}()
			group.Wait()
			fmt.Printf("sample=%d mode=%s core_preparation_ms=%d terminal_ms=%d herdr_ms=%d terminal_error=%v herdr_error=%v time=%s\n", sample+1, mode, time.Since(started).Milliseconds(), terminalTime.Milliseconds(), herdrTime.Milliseconds(), terminalErr, herdrErr, time.Now().Format(time.RFC3339))
			if terminalErr != nil || herdrErr != nil {
				return fmt.Errorf("core preparation failed")
			}
			actual := "whole"
			if mode == "download" {
				actual = "download"
			}
			if !strings.Contains(installLog.String(), "terminal service install: "+actual+",") {
				return fmt.Errorf("requested %s path was not exercised", mode)
			}
		}
	}
	if *installedClient != "" {
		if err := setup.Exec(ctx, connection, `rm -rf "$HOME/.local/fennec/terminal"; rm -f "$HOME/.local/fennec/bin/fennec-terminal"`); err != nil {
			return err
		}
		testHome, err := os.MkdirTemp("", "fen792-client-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(testHome)
		if err := runta.SaveSelectedRuntime(testHome, account.ID, runtime.ID); err != nil {
			return err
		}
		input, err := json.Marshal(map[string]string{"token": created.Data.Key})
		if err != nil {
			return err
		}
		command := exec.CommandContext(ctx, *installedClient, "prepare-runtime")
		command.Env = append(os.Environ(), "HOME="+testHome, "FENNEC_RUNTA_ENV=integration", "FENNEC_TEST_MODE=1")
		command.Stdin = bytes.NewReader(input)
		started := time.Now()
		output, prepareErr := command.CombinedOutput()
		for _, line := range strings.Split(string(output), "\n") {
			if strings.Contains(line, "terminal service install:") || strings.Contains(line, "terminal service download verified:") || strings.Contains(line, "session preparation stage=") {
				fmt.Println(line)
			}
		}
		fmt.Printf("installed_client_preparation_ms=%d error=%v time=%s\n", time.Since(started).Milliseconds(), prepareErr, time.Now().Format(time.RFC3339))
		if prepareErr != nil {
			return fmt.Errorf("installed client preparation failed: %w", prepareErr)
		}
		if !bytes.Contains(output, []byte("terminal service install: download, 0 bytes sent")) {
			return fmt.Errorf("installed client did not exercise a zero-upload download")
		}
		if !bytes.Contains(output, []byte("source=runfennec.com version="+*version+" ")) {
			return fmt.Errorf("installed client did not verify the expected release version")
		}
	}
	return nil
}
