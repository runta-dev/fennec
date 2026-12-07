package agentservice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fennec/internal/agent"
	"fennec/internal/agentcmd"
	"fennec/internal/agentconfig"
	"fennec/internal/setup"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type Profile struct {
	Agent              string            `json:"agent"`
	Mode               string            `json:"mode"`
	Model              string            `json:"model,omitempty"`
	Gateway            string            `json:"gateway,omitempty"`
	Token              string            `json:"token,omitempty"`
	Revision           uint64            `json:"revision"`
	CredentialRevision uint64            `json:"credential_revision"`
	GatewayFiles       map[string]string `json:"gateway_files,omitempty"`
}

func profileName(id string) (string, error) {
	for _, item := range agent.HarnessCatalog() {
		if item.ID == id {
			return "agent-" + agent.ConfigID(id) + ".json", nil
		}
	}
	return "", errors.New("unknown agent")
}

func (service Service) Profile(id string) (Profile, error) {
	profile := Profile{Agent: agent.ConfigID(id), Mode: "native"}
	name, err := profileName(id)
	if err != nil {
		return profile, err
	}
	root, err := os.OpenRoot(service.Scope.Home)
	if err != nil {
		return profile, err
	}
	defer root.Close()
	data, err := root.ReadFile(name)
	if os.IsNotExist(err) {
		return profile, nil
	}
	if err != nil {
		return profile, err
	}
	if err := json.Unmarshal(data, &profile); err != nil {
		return Profile{}, errors.New("invalid agent profile")
	}
	if profile.Agent != agent.ConfigID(id) {
		return Profile{}, errors.New("agent profile identity mismatch")
	}
	return profile, nil
}

func (service Service) Configure(profile Profile) (Profile, error) {
	name, err := profileName(profile.Agent)
	if err != nil {
		return Profile{}, err
	}
	profile.Agent = agent.ConfigID(profile.Agent)
	switch profile.Mode {
	case "native", "disabled":
		profile.Gateway, profile.Token = "", ""
		profile.GatewayFiles = nil
	case "magpie":
		if agentcmd.NativeOnly(profile.Agent) || profile.Gateway == "" || profile.Token == "" {
			return Profile{}, errors.New("Magpie account and gateway required")
		}
		if _, err := setup.ParseAgentModel("Agent model " + profile.Model); err != nil {
			return Profile{}, err
		}
		if _, err := agentconfig.Gateway(profile.Agent, profile.Gateway, profile.Token, profile.Model, profile.GatewayFiles); err != nil {
			return Profile{}, err
		}
	default:
		return Profile{}, errors.New("invalid provider mode")
	}
	if strings.ContainsAny(profile.Token+profile.Gateway+profile.Model, "\x00\r\n") {
		return Profile{}, errors.New("invalid provider configuration")
	}
	previous, err := service.Profile(profile.Agent)
	if err != nil {
		return Profile{}, err
	}
	if profile.Revision != previous.Revision {
		return Profile{}, errors.New("agent configuration revision conflict")
	}
	profile.Revision = previous.Revision + 1
	profile.CredentialRevision = previous.CredentialRevision + 1
	return service.saveProfile(name, profile)
}

func (service Service) bumpCredentials(id string) error {
	profile, err := service.Profile(id)
	if err != nil {
		return err
	}
	name, err := profileName(id)
	if err != nil {
		return err
	}
	profile.CredentialRevision++
	_, err = service.saveProfile(name, profile)
	return err
}

func (service Service) saveProfile(name string, profile Profile) (Profile, error) {
	data, err := json.Marshal(profile)
	if err != nil {
		return Profile{}, err
	}
	file, err := os.CreateTemp(service.Scope.Home, ".agent-profile-")
	if err != nil {
		return Profile{}, err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return Profile{}, err
	}
	if closeErr != nil {
		return Profile{}, closeErr
	}
	if err := os.Rename(file.Name(), filepath.Join(service.Scope.Home, name)); err != nil {
		return Profile{}, err
	}
	return profile, nil
}

func (profile Profile) Public() Profile {
	profile.Token = ""
	profile.GatewayFiles = nil
	return profile
}

func (service Service) Models(ctx context.Context, id string) ([]string, error) {
	profile, err := service.Profile(id)
	if err != nil {
		return nil, err
	}
	if profile.Mode != "magpie" {
		return nil, errors.New("Magpie profile required")
	}
	return setup.GatewayModels(ctx, profile.Gateway, profile.Token)
}

type Prepared struct {
	Environment   []string
	Configuration agentconfig.Configuration
	Secrets       []string
	Profile       Profile
	before        map[string]string
}

func (service Service) Prepare(ctx context.Context, id, home string, inherited []string) (Prepared, error) {
	profile, err := service.Profile(id)
	result := Prepared{Profile: profile}
	if err != nil {
		return result, err
	}
	if profile.Mode == "disabled" {
		return result, errors.New("agent account disconnected")
	}
	if profile.Mode == "magpie" {
		result.Configuration, err = agentconfig.Gateway(id, profile.Gateway, profile.Token, profile.Model, profile.GatewayFiles)
		result.Environment = append([]string{}, inherited...)
		for key, value := range result.Configuration.Environment {
			result.Environment = append(result.Environment, key+"="+value)
		}
		result.Secrets = []string{profile.Token}
		for _, data := range result.Configuration.Files {
			result.Secrets = append(result.Secrets, credentialStrings(data)...)
		}
		return result, err
	}
	accounts, err := setup.SnapshotNativeAgent(ctx, service.Scope.Home, agent.ConfigID(id))
	if err != nil {
		return result, err
	}
	result.before = accounts.Files
	if _, err := setup.ApplyNativeAccounts(ctx, home, accounts); err != nil {
		return result, err
	}
	result.Environment, err = setup.NativeAgentEnvironmentWithBase(home, agent.ConfigID(id), inherited)
	if err != nil {
		return result, err
	}
	for _, encoded := range accounts.Files {
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return result, err
		}
		result.Secrets = append(result.Secrets, credentialStrings(data)...)
	}
	return result, nil
}

func credentialStrings(data []byte) []string {
	var value any
	if json.Unmarshal(data, &value) != nil {
		var table map[string]any
		if toml.Unmarshal(data, &table) != nil {
			return nil
		}
		value = table
	}
	var result []string
	var visit func(any)
	visit = func(value any) {
		switch item := value.(type) {
		case string:
			if len(item) >= 8 {
				result = append(result, item)
			}
		case map[string]any:
			for _, child := range item {
				visit(child)
			}
		case []any:
			for _, child := range item {
				visit(child)
			}
		}
	}
	visit(value)
	return result
}

func (service Service) Collect(ctx context.Context, prepared Prepared, home string) error {
	current, err := service.Profile(prepared.Profile.Agent)
	if err != nil {
		return err
	}
	if current.Revision != prepared.Profile.Revision || current.Mode != "native" {
		return nil
	}
	accounts, err := setup.SnapshotNativeAgent(ctx, home, prepared.Profile.Agent)
	if err != nil {
		return err
	}
	written, err := setup.ReconcileNativeRefresh(ctx, service.Scope.Home, prepared.Profile.Agent, prepared.before, accounts.Files)
	if written {
		if revisionErr := service.bumpCredentials(prepared.Profile.Agent); revisionErr != nil {
			return revisionErr
		}
	}
	return err
}
