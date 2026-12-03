package tailnet

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
)

// Workers lists the computers the user added as worker computers (FEN-771).
func Workers(home string) []Computer {
	return loadComputers(paths{home})
}

func (p paths) thisMac() string {
	return filepath.Join(p.home, ".config/fennec/tailnet-this-mac.json")
}

// ThisMacWork reports whether the user lets Fennec run builds and tests on
// the Mac running Fennec when the cloud computer is busy. It is off unless
// the user turned it on: that Mac is the computer they are using (FEN-771).
func ThisMacWork(home string) bool {
	var choice struct {
		Work bool `json:"work"`
	}
	data, err := os.ReadFile(paths{home}.thisMac())
	if err != nil || json.Unmarshal(data, &choice) != nil {
		return false
	}
	return choice.Work
}

// SetThisMacWork saves the user's choice for ThisMacWork.
func SetThisMacWork(ctx context.Context, home string, r Request) (Status, error) {
	p := paths{home}
	data, _ := json.Marshal(map[string]bool{"work": r.Work})
	if err := os.MkdirAll(filepath.Dir(p.thisMac()), 0700); err != nil {
		return Status{}, err
	}
	tmp := p.thisMac() + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return Status{}, err
	}
	if err := os.Rename(tmp, p.thisMac()); err != nil {
		return Status{}, err
	}
	return ReadStatus(ctx, home, false), nil
}

var deviceAlias = regexp.MustCompile(`^fennec-device-[a-f0-9]{8,64}$`)

// ThisMacAlias is the SSH alias of the Mac with Fennec device id device,
// through the Fennec relay, or "" when that Mac has none here.
func ThisMacAlias(home, device string) string {
	alias := "fennec-device-" + device
	if !thisMacAlias(home, alias) {
		return ""
	}
	return alias
}

func thisMacAlias(home, alias string) bool {
	if !deviceAlias.MatchString(alias) {
		return false
	}
	info, err := os.Stat(filepath.Join(home, ".ssh", "fennec", alias[len("fennec-device-"):]+".conf"))
	return err == nil && info.Mode().IsRegular()
}

// Installed reports whether Tailscale is installed on this computer.
func Installed(home string) bool { return paths{home}.installed() }
