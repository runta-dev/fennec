package main

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func configDigest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func overrideCodexConfig(data []byte, overrides map[string]any) ([]byte, error) {
	if len(overrides) == 0 {
		return data, nil
	}
	var config map[string]any
	if err := toml.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	for key, value := range overrides {
		parts := strings.Split(key, ".")
		section := config
		for _, part := range parts[:len(parts)-1] {
			child, exists := section[part].(map[string]any)
			if !exists {
				child = map[string]any{}
				section[part] = child
			}
			section = child
		}
		section[parts[len(parts)-1]] = value
	}
	return toml.Marshal(config)
}
