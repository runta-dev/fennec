package main

import (
	"fennec/fenbase"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func mockProfile(def definition, endpoint string) (fenbase.HarnessConfig, error) {
	profile := fenbase.HarnessConfig{Environment: map[string]string{}, Files: map[string]string{}, RemoteToolsOnly: true}
	binary, err := exec.LookPath(def.Binary)
	if err != nil {
		return profile, err
	}
	def.Binary = binary
	command, paths, err := pinnedCommand(def)
	if err != nil {
		return profile, err
	}
	if def.ID == "claude" {
		command = []string{command[0], "--print", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}
	}
	if def.ID == "pi" {
		command = append(command[:len(command)-len(def.Args)], "--mode", "rpc", "--provider", "mock", "--model", "fenbase-mock")
	}
	home, err := os.MkdirTemp("", "fenbase-profile-")
	if err != nil {
		return profile, err
	}
	defer os.RemoveAll(home)
	environment, err := mockSetup(def, home, endpoint)
	if err != nil {
		return profile, err
	}
	profile.Command, profile.ReadOnly = command, paths
	address, err := url.Parse(endpoint)
	if err != nil {
		return profile, err
	}
	profile.NetworkAllow = []string{address.Host}
	for _, value := range environment {
		key, content, _ := strings.Cut(value, "=")
		profile.Environment[key] = content
	}
	err = filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		name, err := filepath.Rel(home, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err == nil {
			profile.Files[name] = string(data)
		}
		return err
	})
	if def.ID == "zcode" {
		profile.SessionModel = map[string]any{"providerId": "mock", "modelId": "fenbase-mock", "options": map[string]string{"reasoningLevel": "disabled"}}
		profile.ThoughtLevel = "disabled"
	}
	return profile, err
}
