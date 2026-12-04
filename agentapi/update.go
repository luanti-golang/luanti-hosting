package agentapi

import (
	"regexp"
	"strings"
)

// The update endpoints tell an agent or relay which version of its own image
// it should run. They are deliberately outside the versioned APIs and accept
// any protocol header, so that an agent or relay too old for the current
// protocol still learns about its update. Their paths and UpdateInfo must
// never change incompatibly: every version ever released depends on them.
const (
	UpdatePath      = "/api/agent/update" // agent credentials
	RelayUpdatePath = "/api/relay/update" // relay credentials
)

// UpdateInfo is the answer of the update endpoints.
type UpdateInfo struct {
	// Version is the tag (e.g. "1.2.0") or digest ("sha256:...") of the
	// image to run. The repository is the one the agent or relay already runs
	// from: the manager cannot point a node at another image. Empty means
	// automatic updates are off.
	Version string `json:"version"`
}

// UpdateState says where a self-update stands.
type UpdateState string

const (
	UpdateInProgress UpdateState = "UPDATING"
	UpdateFailed     UpdateState = "FAILED"
)

// UpdateStatus is reported in the heartbeat while an update runs or after it
// failed. Without it the agent or relay runs the image it reports.
type UpdateStatus struct {
	Target  string      `json:"target"` // the image reference it updates to
	State   UpdateState `json:"state"`
	Message string      `json:"message,omitempty"`
	Time    int64       `json:"time"` // unix time of the last change
}

var (
	tagRegex    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	digestRegex = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ValidUpdateVersion reports whether v is an image tag or a sha256 digest.
func ValidUpdateVersion(v string) bool {
	return tagRegex.MatchString(v) || digestRegex.MatchString(v)
}

// ImageRepository strips the tag and digest from an image reference:
// "ghcr.io/org/agent:1.0" and "ghcr.io/org/agent@sha256:..." both give
// "ghcr.io/org/agent". A port in the registry host is kept.
func ImageRepository(ref string) string {
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	return ref
}

// ImageVersion returns the tag or digest of an image reference, or "" if it
// has neither (which docker reads as "latest").
func ImageVersion(ref string) string {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref[i+1:]
	}
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[i+1:]
	}
	return ""
}

// ImageRef combines a repository with a tag or digest from UpdateInfo.
func ImageRef(repository, version string) string {
	if digestRegex.MatchString(version) {
		return repository + "@" + version
	}
	return repository + ":" + version
}
