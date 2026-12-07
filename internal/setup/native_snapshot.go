package setup

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func ReconcileNativeRefresh(ctx context.Context, home, agent string, before, after map[string]string) (bool, error) {
	written := false
	_, unlock, err := lockNativeRoot(ctx, home)
	if err != nil {
		return written, err
	}
	defer unlock()
	root, _, err := NativeAccountRoot(home, agent)
	if err != nil {
		return written, err
	}
	for name, encoded := range after {
		if NativeCredentialAgent(name) != agent {
			continue
		}
		original, err := base64.StdEncoding.DecodeString(before[name])
		if err != nil {
			return written, err
		}
		updated, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return written, err
		}
		if bytes.Equal(original, updated) {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(name))
		current, err := readNativeFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return written, err
		}
		merged, changed := ResolveMacCredential(ctx, name, current, updated, bytes.Equal(current, original))
		if !changed {
			continue
		}
		if err := atomicCredential(path, merged, credentialWrite{path: path, previous: current, existed: true}); err != nil {
			return written, err
		}
		written = true
	}
	return written, nil
}

func SnapshotNativeAgent(ctx context.Context, home, agent string) (ModelAccountsRequest, error) {
	result := ModelAccountsRequest{Version: 1, Native: true, DeferCatalog: true, Agents: []string{agent}, Files: map[string]string{}}
	_, unlock, err := lockNativeRoot(ctx, home)
	if err != nil {
		return result, err
	}
	defer unlock()
	root, _, err := NativeAccountRoot(home, agent)
	if err != nil {
		return result, err
	}
	for name := range nativeFiles {
		if name != "env.json" && !strings.HasPrefix(name, agent+"/") {
			continue
		}
		data, err := readNativeFile(filepath.Join(root, filepath.FromSlash(name)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return result, err
		}
		if name == "env.json" {
			var environment map[string]string
			if err := json.Unmarshal(data, &environment); err != nil {
				return result, err
			}
			for key := range environment {
				if !nativeEnvForAgent(agent, key) {
					delete(environment, key)
				}
			}
			data, err = json.Marshal(environment)
			if err != nil {
				return result, err
			}
		}
		result.Files[name] = base64.StdEncoding.EncodeToString(data)
	}
	if _, exists := result.Files["env.json"]; !exists {
		result.Files["env.json"] = base64.StdEncoding.EncodeToString([]byte("{}"))
	}
	return result, nil
}
