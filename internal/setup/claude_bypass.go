package setup

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

// AcceptClaudeBypassMode records in configDir/settings.json that the user
// already accepted Claude Code's one-time "Bypass Permissions mode" warning.
// Cloud sessions always start Claude Code with --permission-mode
// bypassPermissions inside the Runta runtime, and an unattended thread session
// has nobody to answer that dialog: without this key it waits at "No, exit"
// forever. A config directory that has never been signed in on a desktop
// (the standalone fen CLI on a fresh Linux machine) lacks it (FEN-540).
// Every other key is kept; a file that can't be parsed is left alone.
func AcceptClaudeBypassMode(configDir string) error {
	claudeTrustMu.Lock()
	defer claudeTrustMu.Unlock()
	path := filepath.Join(configDir, "settings.json")
	top := map[string]json.RawMessage{}
	b, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return err
	default:
		if json.Unmarshal(b, &top) != nil || top == nil {
			return nil
		}
	}
	var accepted bool
	if json.Unmarshal(top["skipDangerousModePermissionPrompt"], &accepted) == nil && accepted {
		return nil
	}
	top["skipDangerousModePermissionPrompt"] = json.RawMessage("true")
	out, err := json.Marshal(top)
	if err != nil {
		return err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, out, "", "  "); err != nil {
		return err
	}
	pretty.WriteByte('\n')
	return writeClaudeProfile(path, pretty.Bytes())
}
