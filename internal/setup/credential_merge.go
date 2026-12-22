package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

type CredentialMigrationReport struct {
	Received  int `json:"received"`
	Updated   int `json:"updated"`
	Preserved int `json:"preserved"`
	Ambiguous int `json:"ambiguous"`
	// Revived counts revoked cloud copies replaced by the Mac's working
	// sign-in, Removed accounts removed on the Mac and so from the cloud
	// (FEN-472).
	Revived int `json:"revived,omitempty"`
	Removed int `json:"removed,omitempty"`
}
type credentialPair struct {
	Source string `json:"source"`
	Remote string `json:"remote"`
}
type credentialWrite struct {
	path     string
	data     []byte
	previous []byte
	existed  bool
}

var errCredentialChanged = errors.New("remote credential changed during migration")

func credentialHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func parseCredentialJSON(data []byte) (any, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return nil, fmt.Errorf("invalid credential JSON")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("invalid credential JSON")
	}
	return value, nil
}
func normalizedCredentialHash(value any) string {
	data, _ := json.Marshal(value)
	return credentialHash(data)
}

// This encoder reads the old Python baseline without changing its interpretation.
// New per-login baselines retain separate source and remote digests.
func legacyCredentialJSON(value any) []byte {
	switch v := value.(type) {
	case nil:
		return []byte("null")
	case bool:
		if v {
			return []byte("true")
		}
		return []byte("false")
	case string:
		var out strings.Builder
		out.WriteByte('"')
		for _, r := range v {
			switch r {
			case '"', '\\':
				out.WriteByte('\\')
				out.WriteRune(r)
			case '\b':
				out.WriteString(`\b`)
			case '\f':
				out.WriteString(`\f`)
			case '\n':
				out.WriteString(`\n`)
			case '\r':
				out.WriteString(`\r`)
			case '\t':
				out.WriteString(`\t`)
			default:
				if r < 32 || r >= 128 {
					if r > 65535 {
						a, b := utf16.EncodeRune(r)
						fmt.Fprintf(&out, `\u%04x\u%04x`, a, b)
					} else {
						fmt.Fprintf(&out, `\u%04x`, r)
					}
				} else {
					out.WriteRune(r)
				}
			}
		}
		out.WriteByte('"')
		return []byte(out.String())
	case json.Number:
		text := string(v)
		if !strings.ContainsAny(text, ".eE") {
			return []byte(text)
		}
		f, err := v.Float64()
		if err != nil {
			return []byte(text)
		}
		format := byte('f')
		if math.Abs(f) >= 1e16 || (f != 0 && math.Abs(f) < 1e-4) {
			format = 'e'
		}
		text = strconv.FormatFloat(f, format, -1, 64)
		if format == 'f' && !strings.Contains(text, ".") {
			text += ".0"
		}
		return []byte(text)
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			parts[i] = string(legacyCredentialJSON(item))
		}
		return []byte("[" + strings.Join(parts, ", ") + "]")
	case map[string]any:
		keys := []string{}
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := []string{}
		for _, key := range keys {
			parts = append(parts, string(legacyCredentialJSON(key))+": "+string(legacyCredentialJSON(v[key])))
		}
		return []byte("{" + strings.Join(parts, ", ") + "}")
	default:
		data, _ := json.Marshal(value)
		return data
	}
}
func credentialTruth(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case map[string]any:
		return len(v) > 0
	case []any:
		return len(v) > 0
	case json.Number:
		value, err := v.Float64()
		return err == nil && value != 0
	default:
		return true
	}
}
func credentialText(value any) string { s, _ := value.(string); return s }
func readCredentialFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return nil, fmt.Errorf("invalid credential store")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("credential store unreadable")
	}
	return data, nil
}
func atomicCredential(path string, data []byte, expected ...credentialWrite) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".fennec-")
	if err != nil {
		return fmt.Errorf("credential staging failed")
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return fmt.Errorf("credential write failed")
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("credential sync failed")
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("credential close failed")
	}
	if len(expected) > 0 {
		current, err := readCredentialFile(path)
		if expected[0].existed {
			if err != nil || !bytes.Equal(current, expected[0].previous) {
				return errCredentialChanged
			}
		} else if !os.IsNotExist(err) {
			return errCredentialChanged
		}
	}
	if err = os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("credential publication failed")
	}
	return nil
}

// ReceiveCredentials never logs or returns credential material. Conflicting
// refreshes of an existing subscription are reconciled per identity; they do
// not prevent unrelated agents or the cloud environment from being prepared.
func ReceiveCredentials(home string, input io.Reader) (CredentialMigrationReport, error) {
	report := CredentialMigrationReport{}
	root := filepath.Join(home, ".config/magpie")
	if err := os.MkdirAll(root, 0700); err != nil {
		return report, fmt.Errorf("credential directory unavailable")
	}
	lock, err := os.OpenFile(filepath.Join(root, ".fennec-migration.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return report, fmt.Errorf("credential lock unavailable")
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return report, fmt.Errorf("credential lock failed")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	marker := filepath.Join(root, ".fennec-migration.json")
	baseline := map[string]json.RawMessage{}
	if data, err := readCredentialFile(marker); err == nil {
		if json.Unmarshal(data, &baseline) != nil {
			return report, fmt.Errorf("invalid migration baseline")
		}
	} else if !os.IsNotExist(err) {
		return report, err
	}
	var incoming map[string]string
	decoder := json.NewDecoder(io.LimitReader(input, (16<<20)+1024))
	if decoder.Decode(&incoming) != nil {
		return report, fmt.Errorf("invalid migration envelope")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return report, fmt.Errorf("invalid migration envelope")
	}
	names := []string{}
	for name := range incoming {
		if name != "providers.json" && name != "logins.json" && name != "plugin-auth.json" && name != "migrations.json" && name != "plugin-providers.json" {
			return report, fmt.Errorf("unsupported credential store")
		}
		names = append(names, name)
	}
	sort.Strings(names)
	writes := []credentialWrite{}
	// Codex folders whose revoked sign-in is set aside once the stores are
	// written (revokedCodexFolder).
	var asideFolders []string
	getLegacy := func(key string) string { var value string; json.Unmarshal(baseline[key], &value); return value }
	setLegacy := func(key, value string) { baseline[key], _ = json.Marshal(value) }
	for _, name := range names {
		data, err := base64.StdEncoding.DecodeString(incoming[name])
		if err != nil || len(data) > 4<<20 {
			return report, fmt.Errorf("invalid credential payload")
		}
		parsed, err := parseCredentialJSON(data)
		if err != nil {
			return report, err
		}
		report.Received++
		// What the Mac withheld for consent (FEN-1264): still on the Mac,
		// only not sent, so never taken for a removal there.
		withheld := map[string]bool{}
		if doc, ok := parsed.(map[string]any); ok && (name == "providers.json" || name == "plugin-auth.json") {
			field := withheldProvidersField
			if name == "plugin-auth.json" {
				field = withheldPluginKey
			}
			if list, ok := doc[field].([]any); ok {
				for _, item := range list {
					if id := credentialText(item); id != "" {
						withheld[id] = true
					}
				}
			}
			if _, ok := doc[field]; ok {
				delete(doc, field)
				data, _ = json.Marshal(doc)
			}
		}
		var switches map[string]any
		if doc, ok := parsed.(map[string]any); ok && name == "providers.json" {
			switches, _ = doc[providerSwitchesField].(map[string]any)
			if _, ok := doc[providerSwitchesField]; ok {
				delete(doc, providerSwitchesField)
				data, _ = json.Marshal(doc)
			}
		}
		path := filepath.Join(root, name)
		previous, err := readCredentialFile(path)
		exists := err == nil
		if err != nil && !os.IsNotExist(err) {
			return report, err
		}
		// original is what is on disk; previous may carry the Mac's switches
		// for withheld providers, which are written even when nothing else of
		// the store changed.
		original := previous
		if name == "providers.json" && exists {
			if next, changed := applyProviderSwitches(parsed, previous, switches, baseline); changed {
				previous = next
			}
		}
		keepSwitches := func() {
			if !bytes.Equal(original, previous) {
				writes = append(writes, credentialWrite{path: path, data: previous, previous: original, existed: true})
			}
		}
		switch name {
		case "logins.json":
			source, ok := parsed.([]any)
			if !ok {
				return report, fmt.Errorf("invalid subscription store")
			}
			remote := []any{}
			if exists {
				value, err := parseCredentialJSON(previous)
				if err != nil {
					return report, err
				}
				var ok bool
				remote, ok = value.([]any)
				if !ok {
					return report, fmt.Errorf("invalid remote subscription store")
				}
			}
			for _, value := range remote {
				if _, ok := value.(map[string]any); !ok {
					return report, fmt.Errorf("invalid remote subscription record")
				}
			}
			// FEN-472: every account the Mac has, synced or not, to tell an
			// account removed on the Mac from one it only keeps to itself.
			onMac := map[string]bool{}
			for _, value := range source {
				if entry, ok := value.(map[string]any); ok {
					onMac["login:"+credentialHash(legacyCredentialJSON([]any{credentialText(entry["agent"]), credentialText(entry["id"])}))] = true
				}
			}
			for _, value := range source {
				entry, ok := value.(map[string]any)
				if !ok {
					return report, fmt.Errorf("invalid subscription record")
				}
				agent, id, user := credentialText(entry["agent"]), credentialText(entry["id"]), credentialText(entry["user"])
				if id == "" || !credentialTruth(entry["auth"]) || credentialTruth(entry["home"]) || credentialTruth(entry["hidden"]) || credentialTruth(entry["own"]) || strings.HasPrefix(agent, "plugin:") {
					continue
				}
				matches := []int{}
				for i, value := range remote {
					existing := value.(map[string]any)
					if existing["agent"] == agent && existing["id"] == id {
						matches = append(matches, i)
					}
				}
				// A stable ID takes precedence over display-name/user fallbacks. Missing
				// user names must never cause every login for an agent to match.
				if len(matches) == 0 && user != "" {
					for i, value := range remote {
						existing := value.(map[string]any)
						if existing["agent"] == agent && existing["user"] == user {
							matches = append(matches, i)
						}
					}
				}
				key := "login:" + credentialHash(legacyCredentialJSON([]any{agent, id}))
				sourceHash := normalizedCredentialHash(entry["auth"])
				if len(matches) == 0 {
					remote = append(remote, entry)
					setLegacy(key, credentialHash(legacyCredentialJSON(entry["auth"])))
					baseline["v2:"+key], _ = json.Marshal(credentialPair{sourceHash, sourceHash})
					continue
				}
				if len(matches) != 1 {
					report.Ambiguous++
					report.Preserved++
					continue
				}
				existing := remote[matches[0]].(map[string]any)
				if folder, ok := revokedCodexFolder(home, existing, entry); ok {
					// FEN-472: the cloud's copy of this account sits in a Codex
					// folder of its own that nothing keeps signed in (a copy left
					// by an older layout), and ChatGPT revoked it: one refresh
					// token on two computers, the Mac's refresh revoked the copy.
					// Take the Mac's sign-in as an access-only copy (magpie never
					// renews it, so it can't revoke the Mac's again; the Mac's
					// refreshes reach the cloud with every change) and set the
					// dead folder's sign-in aside, so magpie stops reading it.
					existing["auth"] = entry["auth"]
					existing["accessOnly"] = true
					for _, k := range []string{"home", "lapsed", "refused", "renewed"} {
						delete(existing, k)
					}
					asideFolders = append(asideFolders, folder)
					sourceHash := normalizedCredentialHash(entry["auth"])
					setLegacy(key, credentialHash(legacyCredentialJSON(entry["auth"])))
					baseline["v2:"+key], _ = json.Marshal(credentialPair{Source: sourceHash, Remote: sourceHash})
					report.Revived++
					continue
				}
				if credentialTruth(existing["hidden"]) || credentialTruth(existing["home"]) || credentialTruth(existing["own"]) {
					report.Preserved++
					continue
				}
				currentHash := normalizedCredentialHash(existing["auth"])
				localID, localIAT, _, localKnown := subscriptionTokenMetadata(entry["auth"])
				remoteID, remoteIAT, _, remoteKnown := subscriptionTokenMetadata(existing["auth"])
				if localKnown && remoteKnown && localID != remoteID {
					report.Preserved++
					report.Ambiguous++
					continue
				}
				var pair credentialPair
				json.Unmarshal(baseline["v2:"+key], &pair)
				localChanged, remoteChanged := true, true
				if pair.Source != "" && pair.Remote != "" {
					localChanged = sourceHash != pair.Source
					remoteChanged = currentHash != pair.Remote
				} else if old := getLegacy(key); old != "" {
					localChanged = credentialHash(legacyCredentialJSON(entry["auth"])) != old
					remoteChanged = credentialHash(legacyCredentialJSON(existing["auth"])) != old
				}
				replace := sourceHash != currentHash && localChanged && !remoteChanged
				if sourceHash != currentHash && !localChanged && remoteChanged {
					report.Preserved++
					continue
				}
				if sourceHash != currentHash && localChanged && remoteChanged {
					replace = newerSameSubscription(entry["auth"], existing["auth"])
				}
				if localKnown && remoteKnown && localIAT < remoteIAT {
					replace = false
				}
				if replace {
					existing["auth"] = entry["auth"]
					currentHash = sourceHash
					setLegacy(key, credentialHash(legacyCredentialJSON(entry["auth"])))
				} else if sourceHash != currentHash {
					report.Preserved++
					setLegacy(key, credentialHash(legacyCredentialJSON(entry["auth"])))
				}
				if sourceHash == currentHash {
					setLegacy(key, credentialHash(legacyCredentialJSON(existing["auth"])))
					if staleLapse(existing, entry) {
						// FEN-472 (#929): the cloud's magpie marked this account
						// signed out (Claude Code there switched to another
						// account, which it took for a logout), while the Mac
						// signs in with this very credential and keeps it
						// renewed. The Mac's word holds: the mark goes.
						delete(existing, "lapsed")
						report.Revived++
					}
				}
				baseline["v2:"+key], _ = json.Marshal(credentialPair{Source: sourceHash, Remote: currentHash})
			}
			// FEN-472: an account the Mac sent before (the baseline names it)
			// and has no more was removed there: remove the cloud's copy too.
			// Accounts the cloud signed in to itself have no baseline and stay.
			kept := remote[:0]
			for _, value := range remote {
				existing := value.(map[string]any)
				key := "login:" + credentialHash(legacyCredentialJSON([]any{credentialText(existing["agent"]), credentialText(existing["id"])}))
				_, fromMac := baseline["v2:"+key]
				if fromMac && !onMac[key] && !credentialTruth(existing["home"]) && !strings.HasPrefix(credentialText(existing["agent"]), "plugin:") {
					delete(baseline, "v2:"+key)
					delete(baseline, key)
					report.Removed++
					continue
				}
				kept = append(kept, value)
			}
			remote = kept
			data, _ = json.Marshal(remote)
		case "plugin-auth.json":
			source, ok := parsed.(map[string]any)
			if !ok {
				return report, fmt.Errorf("invalid plugin store")
			}
			remote := map[string]any{}
			if exists {
				value, err := parseCredentialJSON(previous)
				if err != nil {
					return report, err
				}
				var ok bool
				remote, ok = value.(map[string]any)
				if !ok {
					return report, fmt.Errorf("invalid remote plugin store")
				}
			}
			for key, value := range source {
				base := strings.SplitN(key, "#", 2)[0]
				if !allowedPluginCredentialBase.MatchString(base) {
					return report, fmt.Errorf("unsupported plugin credential")
				}
				digest := credentialHash(legacyCredentialJSON(value))
				old := getLegacy("plugin:" + key)
				if current, ok := remote[key]; ok {
					currentHash := credentialHash(legacyCredentialJSON(current))
					if currentHash == digest {
						setLegacy("plugin:"+key, digest)
						continue
					}
					if digest == old {
						continue
					}
					if currentHash != old {
						// Changed on both computers: keep the cloud's, and go on
						// with the rest (FEN-472: one conflict used to refuse
						// the whole sync, every time).
						report.Preserved++
						continue
					}
				}
				remote[key] = value
				setLegacy("plugin:"+key, digest)
			}
			// FEN-472: a plugin sign-in the Mac sent before and has no more
			// (the account was removed there) leaves the cloud too.
			for key := range remote {
				if _, sent := source[key]; sent || withheld[key] {
					continue
				}
				if _, fromMac := baseline["plugin:"+key]; fromMac {
					delete(remote, key)
					delete(baseline, "plugin:"+key)
					report.Removed++
				}
			}
			data, _ = json.Marshal(remote)
		case "migrations.json":
			source, ok := parsed.(map[string]any)
			if !ok {
				return report, fmt.Errorf("invalid migrations store")
			}
			remote := map[string]any{}
			if exists {
				if value, err := parseCredentialJSON(previous); err == nil {
					if m, ok := value.(map[string]any); ok {
						remote = m
					}
				}
			}
			for key, value := range source {
				if allowedPluginCredentialBase.MatchString(key) {
					remote[key] = value
				}
			}
			data, _ = json.Marshal(remote)
		case "plugin-providers.json":
			sourceList, ok := parsed.([]any)
			if !ok {
				return report, fmt.Errorf("invalid plugin providers store")
			}
			pinnedSpecs := map[string]string{}
			if manifestRaw, mErr := os.ReadFile(filepath.Join(root, "plugins.json")); mErr == nil && len(manifestRaw) <= 1<<20 {
				var manifest struct {
					Plugins []struct {
						Spec string `json:"spec"`
					} `json:"plugins"`
				}
				if json.Unmarshal(manifestRaw, &manifest) == nil {
					for _, p := range manifest.Plugins {
						if pkg := splitPluginSpecPackage(p.Spec); pkg != "" {
							pinnedSpecs[pkg] = p.Spec
						}
					}
				}
			}
			var remoteList []any
			if exists {
				if value, err := parseCredentialJSON(previous); err == nil {
					if s, ok := value.([]any); ok {
						remoteList = s
					}
				}
			}
			remoteByID := map[string]map[string]any{}
			for _, item := range remoteList {
				if m, ok := item.(map[string]any); ok {
					if id, _ := m["id"].(string); id != "" {
						remoteByID[id] = m
					}
				}
			}
			merged := make([]any, 0, len(sourceList))
			seenID := map[string]bool{}
			for _, item := range sourceList {
				srcMap, ok := item.(map[string]any)
				if !ok {
					continue
				}
				id, _ := srcMap["id"].(string)
				if id == "" || !allowedPluginCredentialBase.MatchString(id) {
					continue
				}
				if spec, _ := srcMap["spec"].(string); spec != "" {
					if target := pinnedSpecs[splitPluginSpecPackage(spec)]; target != "" {
						srcMap["spec"] = target
					}
				}
				seenID[id] = true
				srcModels, _ := srcMap["models"].([]any)
				srcFellBack, _ := srcMap["fellBack"].(bool)
				if remMap, hasRem := remoteByID[id]; hasRem {
					remModels, _ := remMap["models"].([]any)
					remFellBack, _ := remMap["fellBack"].(bool)
					if srcFellBack && !remFellBack && len(remModels) > len(srcModels) {
						merged = append(merged, remMap)
						continue
					}
				}
				merged = append(merged, srcMap)
			}
			for _, item := range remoteList {
				if remMap, ok := item.(map[string]any); ok {
					if id, _ := remMap["id"].(string); id != "" && !seenID[id] {
						merged = append(merged, remMap)
					}
				}
			}
			data, _ = json.Marshal(merged)
		default:
			digest := credentialHash(data)
			if exists {
				current := credentialHash(previous)
				if current == digest {
					setLegacy(name, digest)
					keepSwitches()
					continue
				}
				if digest == getLegacy(name) {
					keepSwitches()
					continue
				}
				// providers.json always merges entry by entry (FEN-1264): a
				// whole-file replace dropped every provider the Mac did not
				// send, the cloud's own and those withheld for consent.
				if name == "providers.json" {
					if merged, ok := mergeProviderStore(parsed, previous, baseline, withheld); ok {
						data = merged
						setLegacy(name, digest)
						break
					}
				}
				if current != getLegacy(name) {
					// Changed on both computers (the cloud's magpie edits its
					// own providers.json). providers.json merges entry by
					// entry (FEN-472 #866: a provider switched on on the Mac
					// stayed off on the cloud while the whole file was kept);
					// any other store keeps the cloud's and the sync goes on.
					report.Preserved++
					keepSwitches()
					continue
				}
			}
			if name == "providers.json" {
				recordProviderStore(parsed, baseline)
			}
			setLegacy(name, digest)
		}
		if !exists || !bytes.Equal(original, data) {
			writes = append(writes, credentialWrite{path: path, data: data, previous: original, existed: exists})
		}
	}
	// All parsing and conflict checks finish before any credential is published.
	signIns := false
	for _, write := range writes {
		if err := atomicCredential(write.path, write.data, write); err != nil {
			if errors.Is(err, errCredentialChanged) {
				report.Preserved++
				continue
			}
			return report, err
		}
		report.Updated++
		if name := filepath.Base(write.path); name == "logins.json" || name == "plugin-auth.json" {
			signIns = true
		}
	}
	if signIns {
		noticeMagpieWrites(home)
	}
	state, _ := json.Marshal(baseline)
	if err := atomicCredential(marker, state); err != nil {
		return report, err
	}
	for _, folder := range asideFolders {
		auth := filepath.Join(folder, "auth.json")
		_ = os.Rename(auth, auth+".revoked")
	}
	return report, nil
}

// revokedCodexFolder says whether the cloud's record of a Codex account is a
// revoked sign-in in a Codex folder Fennec doesn't run Codex with, while the
// Mac sends a newer, working sign-in of the same ChatGPT account; and which
// folder. Fennec's own Codex folder (~/.local/fennec/native/codex) is kept in
// step by the native credential sync and is never set aside here.
func revokedCodexFolder(home string, existing, entry map[string]any) (string, bool) {
	if credentialText(existing["agent"]) != "codex" || credentialText(entry["agent"]) != "codex" {
		return "", false
	}
	folder := credentialText(existing["home"])
	if folder == "" || !filepath.IsAbs(folder) || credentialTruth(entry["home"]) {
		return "", false
	}
	if !credentialTruth(existing["refused"]) && !strings.Contains(strings.ToLower(credentialText(existing["lapsed"])), "revoked") {
		return "", false
	}
	if credentialTruth(entry["lapsed"]) || credentialTruth(entry["refused"]) {
		return "", false
	}
	managed := filepath.Join(home, ".local/fennec/native/codex")
	if filepath.Clean(folder) == filepath.Clean(managed) || filepath.Dir(filepath.Clean(folder)) != filepath.Clean(home) {
		return "", false
	}
	localID, localIAT, _, localOK := subscriptionTokenMetadata(entry["auth"])
	remoteID, remoteIAT, _, remoteOK := subscriptionTokenMetadata(existing["auth"])
	if !localOK || !remoteOK || localID != remoteID || localIAT <= remoteIAT {
		return "", false
	}
	return filepath.Clean(folder), true
}
func subscriptionTokenMetadata(value any) (string, int64, int64, bool) {
	auth, ok := value.(map[string]any)
	if !ok {
		return "", 0, 0, false
	}
	tokens, ok := auth["tokens"].(map[string]any)
	if !ok {
		return "", 0, 0, false
	}
	token, ok := tokens["access_token"].(string)
	if !ok || len(token) > 65536 {
		return "", 0, 0, false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", 0, 0, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", 0, 0, false
	}
	value, err = parseCredentialJSON(raw)
	if err != nil {
		return "", 0, 0, false
	}
	claims, ok := value.(map[string]any)
	if !ok {
		return "", 0, 0, false
	}
	sub := credentialText(claims["sub"])
	if sub == "" {
		return "", 0, 0, false
	}
	scope, _ := claims["https://api.openai.com/auth"].(map[string]any)
	account := credentialText(scope["chatgpt_account_id"])
	issued, _ := claims["iat"].(json.Number)
	expires, _ := claims["exp"].(json.Number)
	iat, err1 := issued.Int64()
	exp, err2 := expires.Int64()
	if err1 != nil || err2 != nil {
		return "", 0, 0, false
	}
	return credentialText(claims["iss"]) + "\x00" + sub + "\x00" + account, iat, exp, true
}
func newerSameSubscription(local, remote any) bool {
	localID, localIAT, localEXP, localOK := subscriptionTokenMetadata(local)
	remoteID, remoteIAT, _, remoteOK := subscriptionTokenMetadata(remote)
	now := time.Now().Unix()
	return localOK && remoteOK && localID == remoteID && localIAT > remoteIAT && localIAT <= now+300 && localEXP > now
}

// providerEntryKey is the baseline key of one providers.json entry (by id)
// or of one of its other top-level fields (groups, order).
func providerEntryKey(kind, id string) string { return "providers:" + kind + ":" + id }

// recordProviderStore notes what the Mac sent of each provider, so a later
// merge tells an entry the Mac changed from one only the cloud changed.
func recordProviderStore(mac any, baseline map[string]json.RawMessage) {
	doc, ok := mac.(map[string]any)
	if !ok {
		return
	}
	for key, value := range doc {
		if key == "providers" {
			list, _ := value.([]any)
			for _, item := range list {
				if entry, ok := item.(map[string]any); ok && credentialText(entry["id"]) != "" {
					baseline[providerEntryKey("entry", credentialText(entry["id"]))], _ = json.Marshal(credentialHash(legacyCredentialJSON(entry)))
				}
			}
			continue
		}
		baseline[providerEntryKey("field", key)], _ = json.Marshal(credentialHash(legacyCredentialJSON(value)))
	}
}

// mergeProviderStore merges the Mac's providers.json into the cloud's when
// both changed (FEN-472 #866). Per provider (by id), and per other top-level
// field: what the Mac changed since it last sent it (or never sent) is the
// Mac's, as that is where the person edits Magpie; what only the cloud
// changed stays; providers only the cloud has stay; one the Mac sent before
// and has no more is removed. ok is false when either side isn't the
// {"providers": [...]} shape, and the cloud's file is kept whole.
// withheldProvidersField and withheldPluginKey name, in providers.json and
// plugin-auth.json sent to the cloud, the entries the Mac has but withheld
// for consent (ScopeMagpieStores). The cloud strips them before writing.
const (
	withheldProvidersField = "fennecWithheld"
	withheldPluginKey      = "fennec:withheld"
	// providerSwitchesField carries, per withheld provider, the Mac's off and
	// hidden switches: {"devin": {"off": true, "hidden": false}}.
	providerSwitchesField = "fennecSwitches"
)

// providerSwitchNames are the providers.json fields that are choices rather
// than credentials.
var providerSwitchNames = []string{"off", "hidden"}

// applyProviderSwitches sets on the cloud's providers.json the off and hidden
// switches of providers whose entries the Mac withheld. The Mac is where the
// person switches a provider off, and without this a provider no cloud route
// uses stayed on in the cloud's Magpie. Only a switch the Mac changed since
// it last sent it is applied, so one flipped on the cloud stays; a provider
// whose withheld entry is gone from the Mac is switched back on when the Mac
// had switched it off. changed is false when nothing on disk differs.
func applyProviderSwitches(mac any, previous []byte, switches map[string]any, baseline map[string]json.RawMessage) ([]byte, bool) {
	value, err := parseCredentialJSON(previous)
	if err != nil {
		return nil, false
	}
	doc, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	list, ok := doc["providers"].([]any)
	if !ok {
		return nil, false
	}
	sentInFull := map[string]bool{}
	if macDoc, ok := mac.(map[string]any); ok {
		macList, _ := macDoc["providers"].([]any)
		for _, item := range macList {
			if entry, ok := item.(map[string]any); ok {
				sentInFull[credentialText(entry["id"])] = true
			}
		}
	}
	wanted := map[string]map[string]bool{}
	for id, raw := range switches {
		state, ok := raw.(map[string]any)
		if id == "" || !ok {
			continue
		}
		wanted[id] = map[string]bool{}
		for _, name := range providerSwitchNames {
			wanted[id][name] = credentialTruth(state[name])
		}
	}
	const prefix = "providers:switch:"
	for key := range baseline {
		id, ok := strings.CutPrefix(key, prefix)
		if !ok || wanted[id] != nil {
			continue
		}
		if !sentInFull[id] {
			wanted[id] = map[string]bool{} // gone from the Mac: all switches clear
		} else {
			delete(baseline, key) // sent whole again: the entry merge carries it
		}
	}
	changed := false
	for id, state := range wanted {
		mark := ""
		for _, name := range providerSwitchNames {
			if state[name] {
				mark += name + ";"
			}
		}
		var sent *string
		if raw, ok := baseline[prefix+id]; ok {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				sent = &text
			}
		}
		if _, withheldNow := switches[id]; withheldNow {
			baseline[prefix+id], _ = json.Marshal(mark)
		} else {
			delete(baseline, prefix+id)
		}
		// First sight with nothing switched: the cloud's own choice stays.
		if (sent == nil && mark == "") || (sent != nil && *sent == mark) {
			continue
		}
		var entry map[string]any
		for _, item := range list {
			if candidate, ok := item.(map[string]any); ok && credentialText(candidate["id"]) == id {
				entry = candidate
			}
		}
		if entry == nil {
			if mark == "" {
				continue
			}
			entry = map[string]any{"id": id}
			list = append(list, entry)
			changed = true
		}
		for _, name := range providerSwitchNames {
			if state[name] && !credentialTruth(entry[name]) {
				entry[name] = true
				changed = true
			} else if !state[name] && entry[name] != nil {
				delete(entry, name)
				changed = true
			}
		}
	}
	if !changed {
		return nil, false
	}
	doc["providers"] = list
	data, err := json.MarshalIndent(doc, "", "  ")
	return data, err == nil
}

func mergeProviderStore(mac any, previous []byte, baseline map[string]json.RawMessage, withheld map[string]bool) ([]byte, bool) {
	macDoc, ok := mac.(map[string]any)
	if !ok {
		return nil, false
	}
	value, err := parseCredentialJSON(previous)
	if err != nil {
		return nil, false
	}
	cloudDoc, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	macList, ok1 := macDoc["providers"].([]any)
	cloudList, ok2 := cloudDoc["providers"].([]any)
	if !ok1 || !ok2 {
		return nil, false
	}
	sent := func(key string) string {
		var h string
		json.Unmarshal(baseline[key], &h)
		return h
	}
	hash := func(v any) string { return credentialHash(legacyCredentialJSON(v)) }
	macByID := map[string]map[string]any{}
	for _, item := range macList {
		if entry, ok := item.(map[string]any); ok && credentialText(entry["id"]) != "" {
			macByID[credentialText(entry["id"])] = entry
		}
	}
	merged := []any{}
	seen := map[string]bool{}
	for _, item := range cloudList {
		entry, ok := item.(map[string]any)
		id := credentialText(entry["id"])
		if !ok || id == "" {
			merged = append(merged, item)
			continue
		}
		seen[id] = true
		key := providerEntryKey("entry", id)
		m, onMac := macByID[id]
		switch {
		case !onMac && sent(key) != "" && !withheld[id]:
			continue // removed on the Mac
		case !onMac:
			merged = append(merged, entry) // the cloud's own
		case sent(key) == "" || hash(m) != sent(key):
			merged = append(merged, m) // changed on the Mac
		default:
			merged = append(merged, entry)
		}
	}
	for _, item := range macList {
		if entry, ok := item.(map[string]any); ok && !seen[credentialText(entry["id"])] {
			merged = append(merged, entry) // new on the Mac
		}
	}
	out := map[string]any{}
	for k, v := range cloudDoc {
		out[k] = v
	}
	for k, v := range macDoc {
		if k == "providers" {
			continue
		}
		if key := providerEntryKey("field", k); sent(key) == "" || hash(v) != sent(key) {
			out[k] = v
		}
	}
	out["providers"] = merged
	delete(out, withheldProvidersField)
	recordProviderStore(mac, baseline)
	data, err := json.MarshalIndent(out, "", "  ")
	return data, err == nil
}

// staleLapse says the cloud's record of an account carries a sign-out mark
// of its own (no vendor refusal of a credential: Refused empty) while the
// Mac, holding the same credential, has none: the cloud's magpie inferred
// it, and the Mac shows the credential works.
func staleLapse(cloud, mac map[string]any) bool {
	return credentialTruth(cloud["lapsed"]) && !credentialTruth(cloud["refused"]) &&
		!credentialTruth(mac["lapsed"]) && !credentialTruth(mac["refused"])
}
