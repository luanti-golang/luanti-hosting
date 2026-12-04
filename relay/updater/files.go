package updater

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// WriteDesired records the version the manager wants, unless it is recorded
// already.
func WriteDesired(dataDir, version string) error {
	cur := &Desired{}
	if readJSON(DesiredPath(dataDir), cur) == nil && cur.Version == version {
		return nil
	}
	return writeJSON(DesiredPath(dataDir), &Desired{Version: version})
}

// ReadStatus returns what the updater last wrote, or nil without an updater.
func ReadStatus(dataDir string) *Status {
	st := &Status{}
	if readJSON(StatusPath(dataDir), st) != nil {
		return nil
	}
	return st
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
