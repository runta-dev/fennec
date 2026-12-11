package fenbase

import (
	"debug/elf"
	"encoding/json"
	"errors"
	"fennec/internal/agent"
	"fennec/internal/agentservice"
	"os"
	"path/filepath"
)

// installedLaunch describes how Fenbase starts an agent that its own
// installer (agents.install) put into a user's workspace service home, so a
// new server needs no hand-written config.json.harnesses entry. Only agents
// whose native sign-in hosts were checked against a real session are listed;
// the others still need an operator profile.
type installedLaunch struct {
	arguments []string
	network   []string
	native    func(script string) []string
}

var installedLaunches = map[string]installedLaunch{
	"codex": {
		arguments: []string{"app-server", "--listen", "stdio://"},
		network:   []string{"chatgpt.com:443", "api.openai.com:443", "auth.openai.com:443"},
		// The npm package's bin/codex.js only locates this platform binary;
		// the sandbox runs the binary itself, so no node runtime is exposed.
		native: func(script string) []string {
			root := filepath.Join(filepath.Dir(filepath.Dir(script)), "node_modules", "@openai", "codex-linux-x64", "vendor", "*")
			return []string{filepath.Join(root, "bin", "codex"), filepath.Join(root, "codex", "codex")}
		},
	},
}

// launchProfile returns the operator's profile for a harness, or the one
// derived from the agent installed in this service home.
func (server *Server) launchProfile(home, harness string) (HarnessConfig, error) {
	if config, exists := server.Config.Harnesses[harness]; exists && len(config.Command) > 0 {
		return config, nil
	}
	id := agent.ConfigID(harness)
	launch, known := installedLaunches[id]
	path := installedBinary(home, id)
	if !known || path == "" {
		return HarnessConfig{}, errors.New("harness launch profile not configured")
	}
	binary, err := filepath.EvalSymlinks(path)
	if err != nil {
		return HarnessConfig{}, errors.New("installed agent executable is unavailable")
	}
	config := HarnessConfig{RemoteToolsOnly: true, NetworkAllow: append([]string{}, launch.network...)}
	if !nativeExecutable(binary) {
		script := binary
		binary = ""
		for _, pattern := range launch.native(script) {
			matches, _ := filepath.Glob(pattern)
			if len(matches) == 1 && nativeExecutable(matches[0]) {
				binary = matches[0]
				break
			}
		}
		if binary == "" {
			return HarnessConfig{}, errors.New("installed agent has no native executable for this server")
		}
		// The platform package keeps helper programs next to bin/.
		platform := filepath.Dir(filepath.Dir(binary))
		config.ReadOnly = []string{platform}
		config.Version = packageVersion(filepath.Dir(filepath.Dir(platform)))
	}
	config.Command = append([]string{binary}, launch.arguments...)
	return config, nil
}

func nativeExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return false
	}
	file, err := elf.Open(path)
	if err != nil {
		return false
	}
	file.Close()
	return true
}

func packageVersion(directory string) string {
	data, err := os.ReadFile(filepath.Join(directory, "package.json"))
	if err != nil {
		return ""
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &manifest) != nil || len(manifest.Version) > 80 {
		return ""
	}
	return manifest.Version
}

// activeProfile returns the agent's provider profile. An account that was
// imported or restored into the service home (providers.import) but never
// went through provider.accounts has no profile revision yet, and a session
// only receives credentials from a revised profile; this enables the native
// profile the same way provider.accounts does once the account is signed in.
func activeProfile(service agentservice.Service, harness string) (agentservice.Profile, error) {
	profile, err := service.Profile(harness)
	if err != nil || profile.Revision != 0 || profile.Mode != "native" {
		return profile, err
	}
	account, err := service.Account(agent.ConfigID(harness))
	if err != nil || account.Status != "signed_in" {
		return profile, nil
	}
	return service.Configure(agentservice.Profile{Agent: harness, Mode: "native"})
}
