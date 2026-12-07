package agentservice

import (
	"context"
	"encoding/base64"
	"fennec/internal/setup"
)

func WatchRuntimeCredentials(ctx context.Context, home string, changed func([]string) error) error {
	known := map[string]string{}
	for {
		changes, err := setup.WatchNativeCredentials(ctx, home, setup.NativeCredentialWatch{Known: known, WaitMS: 20000})
		if err != nil {
			return err
		}
		known = changes.Digests
		if len(changes.Files) == 0 {
			continue
		}
		var secrets []string
		for _, encoded := range changes.Files {
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return err
			}
			secrets = append(secrets, credentialStrings(data)...)
		}
		if err := changed(secrets); err != nil {
			return err
		}
	}
}
