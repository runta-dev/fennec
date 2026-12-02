package board

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Tags are gone from Fennec (FEN-326). Projects used to carry a tag list
// ("tags": Bug, Feature, …), each channel the tags it gave its requests
// ("tags"), and each request its own ("tag", "tags", "tag_auto"). Nothing
// reads or writes them any more; DropTags removes what older builds left.

// tagKeys are the keys DropTags removes from a project's or a request's file.
var tagKeys = map[string][]string{
	"project": {"tags"},
	"request": {"tag", "tags", "tag_auto"},
}

// DropTags removes the tag keys from every project and request on the board,
// and the "tags" of every project channel. Each change is an ordinary
// replicated commit (the key set to null), so peers drop them too. Files
// without them are left alone, so running it again changes nothing. It
// returns how many files it changed. Each file takes the board lock on its
// own: a commit rewrites the whole journal, and holding the lock for all of
// them would stall agents' replies for many seconds.
func (s Store) DropTags() (int, error) {
	projects, err := os.ReadDir(filepath.Join(s.root(), "projects"))
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	changed := 0
	drop := func(path, kind string) error {
		unlock, err := s.lock()
		if err != nil {
			return err
		}
		defer unlock()
		var value map[string]json.RawMessage
		if err := readJSON(path, &value); err != nil {
			return nil // not ours to repair here
		}
		dirty := false
		for _, key := range tagKeys[kind] {
			if _, ok := value[key]; ok {
				delete(value, key)
				dirty = true
			}
		}
		if kind == "project" {
			var channels []map[string]json.RawMessage
			if json.Unmarshal(value["channels"], &channels) == nil {
				stripped := false
				for _, ch := range channels {
					if _, ok := ch["tags"]; ok {
						delete(ch, "tags")
						stripped = true
					}
				}
				if stripped {
					value["channels"], _ = json.Marshal(channels)
					dirty = true
				}
			}
		}
		if !dirty {
			return nil
		}
		changed++
		return s.commit(path, value)
	}
	for _, entry := range projects {
		if !entry.IsDir() || !projectID.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(s.root(), "projects", entry.Name())
		if err := drop(filepath.Join(dir, "project.json"), "project"); err != nil {
			return changed, err
		}
		requests, _ := filepath.Glob(filepath.Join(dir, "requests", "*.json"))
		for _, path := range requests {
			if object, _ := filepath.Rel(s.root(), path); !validObject(filepath.ToSlash(object)) {
				continue
			}
			if err := drop(path, "request"); err != nil {
				return changed, err
			}
		}
	}
	return changed, nil
}
