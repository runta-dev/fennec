package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ShowMagpieProviders shows again the Magpie providers ids that the cloud had
// hidden, as Magpie's own "show" does for a signed-in account the user removed
// (provider.ShowAccount: hidden, quiet, tucked and forgot cleared). It runs
// only after an explicit import of those providers' sign-ins (FEN-1264):
// importing an account into a provider Magpie hides leaves it without models,
// so the import looks like it did nothing. Preparation and background syncs
// never call it, so a provider removed on the cloud stays removed until the
// owner imports it again.
func ShowMagpieProviders(home string, ids []string) error {
	root := filepath.Join(home, ".config/magpie")
	path := filepath.Join(root, "providers.json")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	want := map[string]bool{}
	for _, id := range ids {
		if id != "" {
			want[id] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	lock, err := os.OpenFile(filepath.Join(root, ".fennec-migration.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return fmt.Errorf("credential lock unavailable")
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return fmt.Errorf("credential lock failed")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	previous, err := readCredentialFile(path)
	if err != nil {
		return err
	}
	value, err := parseCredentialJSON(previous)
	if err != nil {
		return nil // Leave a store this code does not understand.
	}
	doc, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	list, _ := doc["providers"].([]any)
	changed := false
	for _, item := range list {
		entry, ok := item.(map[string]any)
		if !ok || !want[credentialText(entry["id"])] {
			continue
		}
		for _, flag := range []string{"hidden", "quiet", "tucked", "forgot"} {
			if _, set := entry[flag]; set {
				delete(entry, flag)
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	data, _ := json.Marshal(doc)
	return atomicCredential(path, data, credentialWrite{path: path, data: data, previous: previous, existed: true})
}
