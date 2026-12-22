package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"fennec/internal/setup"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// prepareSessionDirectory never generates instructions or rewrites user files.
func prepareSessionDirectory(home string, request LocalLaunch) (string, error) {
	if err := request.Validate(); err != nil {
		return "", err
	}
	root := filepath.Join(home, ".fen")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return "", fmt.Errorf("session root must be a directory")
	}
	cwd := filepath.Join(root, request.ID)
	if err := os.Mkdir(cwd, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if info, err := os.Lstat(cwd); err != nil || !info.IsDir() {
		return "", fmt.Errorf("session directory must not be a symlink")
	}
	if err := previousSessionTemplates.retire(cwd); err != nil {
		return "", err
	}
	return cwd, nil
}

// prepareClaudeProfile readies the Claude Code configuration the launch will
// read. It trusts the Fennec session folder and hides Claude Code's own
// commit and pull request attribution. Through Magpie the gateway token
// already signs Claude in, so first-run onboarding is marked done as well; a
// native account keeps its own onboarding state, which credential sync
// manages.
func prepareClaudeProfile(home, cwd string) error {
	native := setup.NativeAgent(home, "claude")
	configDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if native {
		root, _, err := setup.NativeAccountRoot(home, "claude")
		if err != nil {
			return err
		}
		configDir = filepath.Join(root, "claude")
	} else if configDir == "" {
		configDir = filepath.Join(home, ".claude")
	}
	if err := setup.HideClaudeAttribution(configDir); err != nil {
		return err
	}
	// Every cloud launch passes --permission-mode bypassPermissions (launch.go).
	if err := setup.AcceptClaudeBypassMode(configDir); err != nil {
		return err
	}
	profile := setup.ClaudeProfile(home, configDir)
	if native {
		return setup.TrustClaudeFolders(profile, cwd)
	}
	return setup.PrepareClaudeLaunch(profile, cwd)
}

// Older clients put a generated AGENTS.md in the session directory. Agents
// still load it when reopening that directory. Match only known templates
// after accounting for the session path, ID, and machine-specific fields.
// Keep the signatures here instead of shipping the old instructions.
const (
	oldQuotedValue = `"(?:[^"\\\n]|\\.)*"`
	oldMacWorker   = `This Mac \(turned on by the user\)`
	oldWorker      = `(?:` + oldQuotedValue + `|` + oldMacWorker + `)`
)

var oldMachineFields = regexp.MustCompile(`(?m)^(?:` +
	`(?:- This Mac SSH alias: |- Mac starting directory: |- Primary worker computer for platform steps: SSH alias |The user chose )` + oldQuotedValue +
	`|The user's worker computers \(SSH aliases\): ` + oldWorker + `(?:, ` + oldWorker + `)*` +
	`)`)

func instructionSignature(cwd, text string) string {
	id, _ := json.Marshal(filepath.Base(cwd))
	dir, _ := json.Marshal(cwd)
	text = strings.NewReplacer(string(id), "{id}", string(dir), "{cwd}").Replace(text)
	text = strings.ReplaceAll(text, "fennec-preview://"+filepath.Base(cwd)+"/", "fennec-preview://{id}/")
	text = oldMachineFields.ReplaceAllString(text, "")
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}

// Each release had four combinations of the optional worker sections.
type sessionTemplates map[string]bool

var previousSessionTemplates = sessionTemplates{
	// 522ad171
	"799ada2065d54e364267f772e348e868346e9a45590793381e15321d1e748f98": true,
	"66193311d0d7dee27c5804bccd4dd419924ce085acf1f4651471675d8c858dbe": true,
	"831b0025c54aefac161a6c1121b11eac044b54e1ff4059d2df17dcb0deaf2e5c": true,
	"43179ddbbe40f122f99ee0147301d28c955b26b7bc41e60267cc1fe75afbd4ad": true,
	// dbda09c3
	"9d9a672f4c5e88f20599ce72b6d9af01e7264ecc611435740c525c36f0cfb640": true,
	"6d1159946ac86402909a3f575205867c75ab91dc95049fe88b0eb40c305354c5": true,
	"f7ea055d4a66038cb864d7d1b7e19eae08a7d8fbe0f1848107eb5c9daec8de11": true,
	"3553fb24a00d76bdbab595a17db15be6666d8ef6a184a9a6a88d6fb312a8a53f": true,
	// bb5f128c
	"d6283201c55c4ad77efe66f21ec4372cbf1028df28f01d47b75932e32aadf6df": true,
	"ad07da3f8cb0fd8945022a4f90fc70e9a8ff55d4d4e727244daa9535132565a9": true,
	"ac7bddb7fdbd08b341a21faca9ed6bc6782c690a4fbfb569a1908fe7a9b9d151": true,
	"cf32b4ef2725c8d9d330d07fe723c3be5e6663593c9a3e60d19929de5abf52f9": true,
	// c1146109
	"e8cb489610345620215d17e8c976cad1a4b5df9b5fcceab9766ff9b9b5a4b639": true,
	"1e0141b472539721ee8ef5af47dfb7ac62ebbb937ee5cded2a84c3113070a1db": true,
	"a2a1c1c82ec4c392c4068ad41a7af5bbc8f6a643d770f5fa1dd1f84eed48d49f": true,
	"c3d617dbda2206ee5f3d0865de7d83e4d752f2940a1108707b9deb1ebda01237": true,
}

// Leave unknown, edited, and linked files alone. Move the originals to a
// private, unique backup directory so no earlier backup can be overwritten.
func (templates sessionTemplates) retire(cwd string) error {
	if info, err := os.Lstat(cwd); err != nil || !info.IsDir() {
		return nil
	}
	read := func(name string) string {
		path := filepath.Join(cwd, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<10 {
			return ""
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		return string(data)
	}
	text := read("AGENTS.md")
	if !strings.HasPrefix(text, "# Fennec\n") || !templates[instructionSignature(cwd, text)] {
		return nil
	}
	backup, err := os.MkdirTemp(cwd, ".fennec-retired-*")
	if err != nil {
		return err
	}
	if read("AGENTS.md") != text {
		os.Remove(backup)
		return nil
	}
	if err := os.Rename(filepath.Join(cwd, "AGENTS.md"), filepath.Join(backup, "AGENTS.md.bak")); err != nil {
		os.Remove(backup)
		if os.IsNotExist(err) {
			return nil // Another connection already retired this file.
		}
		return err
	}
	if read("CLAUDE.md") == "@AGENTS.md\n" {
		return os.Rename(filepath.Join(cwd, "CLAUDE.md"), filepath.Join(backup, "CLAUDE.md.bak"))
	}
	return nil
}
