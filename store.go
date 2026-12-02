package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// storeFile lists the Paperless instances added in the UI, in the plugin's
// data directory. It holds the long-lived API tokens, so it is written with
// mode 0600; the password of a login is never stored.
const storeFile = "instances.json"

type record struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

type storedList struct {
	Instances []record `json:"instances"`
}

// store persists the instances. A zero dir means no storage.
type store struct{ dir string }

func (s store) path() string { return filepath.Join(s.dir, storeFile) }

// load reads the list; a missing file is an empty list. Records that no
// longer validate, or repeat a URL, are skipped and reported by position.
func (s store) load() (recs []record, skipped []string, err error) {
	if s.dir == "" {
		return nil, nil, nil
	}
	raw, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var l storedList
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, nil, fmt.Errorf("%s is not valid JSON", storeFile)
	}
	seen := map[string]bool{}
	for i, r := range l.Instances {
		bases, e := normalizeBases(r.URL)
		switch {
		case e != nil || len(bases) != 1:
			skipped = append(skipped, fmt.Sprintf("#%d: invalid URL", i+1))
		case r.Token == "":
			skipped = append(skipped, fmt.Sprintf("#%d: no token", i+1))
		case seen[instanceID(bases[0].String())]:
			skipped = append(skipped, fmt.Sprintf("#%d: URL repeated", i+1))
		default:
			seen[instanceID(bases[0].String())] = true
			r.URL = bases[0].String()
			recs = append(recs, r)
		}
	}
	return recs, skipped, nil
}

// save writes the list atomically (temporary file, synced, renamed), mode 0600.
func (s store) save(recs []record) error {
	if s.dir == "" {
		return errors.New("no data directory")
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(storedList{Instances: append([]record{}, recs...)}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, storeFile+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path())
}
