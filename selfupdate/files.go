package selfupdate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// processStart is when this process started; a health marker carries it, so
// a marker left by an earlier container does not count for the new one.
var processStart = time.Now()

type healthMarker struct {
	Started int64  `json:"started"` // unix nanoseconds
	Version string `json:"version"`
}

// WriteHealth records that this process works: the agent and the relay call
// it after a heartbeat the manager accepted.
func WriteHealth(path, version string) error {
	return writeJSON(path, &healthMarker{Started: processStart.UnixNano(), Version: version})
}

// Healthy reports whether a process started no earlier than the container
// (with a second of slack for clock granularity) wrote the marker at path.
func Healthy(path string, containerStarted time.Time) bool {
	m := &healthMarker{}
	if readJSON(path, m) != nil || containerStarted.IsZero() {
		return false
	}
	return time.Unix(0, m.Started).After(containerStarted.Add(-time.Second))
}

// Result is what a helper leaves behind for the container it updated, or
// the one it rolled back to.
type Result struct {
	Target  string `json:"target"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	Time    int64  `json:"time"`
}

func writeResult(path string, r *Result) error {
	r.Time = time.Now().Unix()
	return writeJSON(path, r)
}

// ReadResult returns the last result at path, or nil.
func ReadResult(path string) *Result {
	r := &Result{}
	if readJSON(path, r) != nil {
		return nil
	}
	return r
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
