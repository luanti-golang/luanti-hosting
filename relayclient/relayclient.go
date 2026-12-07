// Package relayclient is the relay-client: one container per server, next to
// its engine and mtui, that holds the server's tunnel to the relay and
// proxies game and mtui traffic. The agent creates it, configures it through
// desired.json in its config dir and reads its status.json; the relay-client
// has no docker socket and no manager credentials. Because the tunnel lives
// here and not in the agent, an agent update leaves game traffic alone.
package relayclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
	"github.com/luanti-hosting/luanti-hosting/relayclient/tunnel"
	"github.com/luanti-hosting/luanti-hosting/tunnelproto"
	"github.com/sirupsen/logrus"
)

// Command is the agent binary's subcommand that runs the relay-client.
const Command = "relay-client"

// Revision is bumped whenever the relay-client's behaviour changes. The
// agent hashes it into the container spec in place of the image, so an agent
// update does not recreate the relay-clients (and cut off players), but a
// new Revision does.
const Revision = 1

const (
	DesiredFile = "desired.json"
	StatusFile  = "status.json"

	DefaultPollInterval   = 2 * time.Second
	DefaultStatusInterval = 15 * time.Second
	// StaleAfter is how old a status may get before the agent counts the
	// relay-client as disconnected.
	StaleAfter = 45 * time.Second
)

// Desired is what the agent wants of a relay-client.
type Desired struct {
	ServerID string `json:"server_id"`
	// Relay is the node's relay; nil keeps the tunnel closed.
	Relay  *agentapi.DesiredRelay `json:"relay,omitempty"`
	Engine string                 `json:"engine"` // host:port of the engine (UDP)
	UI     string                 `json:"ui"`     // host:port of mtui (TCP)
}

// Status is what a relay-client reports back.
type Status struct {
	Connected bool   `json:"connected"`
	Since     int64  `json:"since,omitempty"` // unix time the tunnel came up
	Error     string `json:"error,omitempty"`
	Updated   int64  `json:"updated"` // unix time of the write
}

// Fresh reports whether the status was written recently enough to trust.
func (s *Status) Fresh(now time.Time) bool {
	return now.Sub(time.Unix(s.Updated, 0)) < StaleAfter
}

// WriteDesired writes desired.json into dir, unless it already holds the
// same content. The file is replaced atomically, so the relay-client never
// reads half of it.
func WriteDesired(dir string, d *Desired) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, DesiredFile)
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, b) {
		return nil
	}
	return writeFileAtomic(path, b)
}

// ReadStatus reads the status.json a relay-client wrote into dir.
func ReadStatus(dir string) (*Status, error) {
	b, err := os.ReadFile(filepath.Join(dir, StatusFile))
	if err != nil {
		return nil, err
	}
	st := &Status{}
	if err = json.Unmarshal(b, st); err != nil {
		return nil, err
	}
	return st, nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(0o644)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Main runs the relay-client with its configuration from the environment
// until ctx ends.
func Main(ctx context.Context) error {
	r := &Runner{
		Dir:         envOr("CONFIG_DIR", "/relay-client"),
		KeyFile:     envOr("TUNNEL_KEY", "/tunnel.key"),
		Fingerprint: os.Getenv("TUNNEL_CERT_FINGERPRINT"),
	}
	logrus.WithFields(logrus.Fields{"config_dir": r.Dir, "revision": Revision}).Info("relay-client starting")
	r.Run(ctx)
	logrus.Info("relay-client stopped")
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// Runner follows desired.json in Dir and keeps status.json up to date.
type Runner struct {
	Dir     string
	KeyFile string // the node's tunnel key and certificate, read-only
	// Fingerprint is the certificate the agent expects in KeyFile; empty
	// accepts any.
	Fingerprint string

	PollInterval   time.Duration // default DefaultPollInterval
	StatusInterval time.Duration // default DefaultStatusInterval
	// Timings adjusts each new tunnel client; for tests.
	Timings func(*tunnel.Client)

	log        *logrus.Entry
	client     *tunnel.Client
	serverID   string // the server the client claims
	lastRaw    []byte // desired.json as last read
	configErr  error  // why the desired state cannot be applied
	lastStatus Status
	lastWrite  time.Time
	writeErr   string // the last failed status write, logged once
}

// Run blocks until ctx ends, then closes the tunnel and reports it closed.
func (r *Runner) Run(ctx context.Context) {
	if r.PollInterval <= 0 {
		r.PollInterval = DefaultPollInterval
	}
	if r.StatusInterval <= 0 {
		r.StatusInterval = DefaultStatusInterval
	}
	r.log = logrus.WithField("component", "relay-client")
	t := time.NewTicker(r.PollInterval)
	defer t.Stop()
	for {
		r.step()
		select {
		case <-ctx.Done():
			if r.client != nil {
				r.client.Close()
			}
			r.writeStatus(Status{Error: "relay-client stopped"}, true)
			return
		case <-t.C:
		}
	}
}

// step applies a changed desired.json and writes the status. A desired
// state that failed (e.g. the key file was not there yet) is tried again.
func (r *Runner) step() {
	raw, err := os.ReadFile(filepath.Join(r.Dir, DesiredFile))
	if err != nil {
		r.lastRaw = nil
		r.closeClient()
		r.setConfigErr(fmt.Errorf("reading %s: %w", DesiredFile, err))
	} else if !bytes.Equal(raw, r.lastRaw) || r.configErr != nil {
		r.lastRaw = raw
		r.setConfigErr(r.apply(raw))
	}
	r.writeStatus(r.status(), false)
}

// setConfigErr records why the desired state cannot be applied, logging
// each new reason once.
func (r *Runner) setConfigErr(err error) {
	if err != nil && (r.configErr == nil || err.Error() != r.configErr.Error()) {
		r.log.WithError(err).Warn("cannot apply the desired state, the tunnel stays closed")
	}
	r.configErr = err
}

func (r *Runner) apply(raw []byte) error {
	d := &Desired{}
	if err := json.Unmarshal(raw, d); err != nil {
		r.closeClient()
		return fmt.Errorf("invalid %s: %w", DesiredFile, err)
	}
	if d.ServerID == "" {
		r.closeClient()
		return fmt.Errorf("invalid %s: no server_id", DesiredFile)
	}
	if r.client != nil && r.serverID != d.ServerID {
		r.closeClient()
	}
	if r.client == nil {
		cert, fp, err := tunnelproto.LoadCert(r.KeyFile)
		if err != nil {
			return fmt.Errorf("tunnel key: %w", err)
		}
		if want := tunnelproto.NormalizeFingerprint(r.Fingerprint); want != "" && fp != want {
			return fmt.Errorf("tunnel key %s has certificate %s, the agent expects %s", r.KeyFile, fp, want)
		}
		c := tunnel.New(cert)
		c.Claim = []string{d.ServerID}
		if r.Timings != nil {
			r.Timings(c)
		}
		r.client, r.serverID = c, d.ServerID
	}
	if d.Relay == nil {
		r.log.Info("no relay known yet, the tunnel stays closed")
	}
	r.client.Apply(d.Relay, map[string]tunnel.Target{d.ServerID: {Engine: d.Engine, UI: d.UI}})
	return nil
}

func (r *Runner) closeClient() {
	if r.client != nil {
		r.client.Close()
		r.client, r.serverID = nil, ""
	}
}

func (r *Runner) status() Status {
	if r.configErr != nil {
		return Status{Error: r.configErr.Error()}
	}
	if r.client == nil {
		return Status{Error: "not configured"}
	}
	st := r.client.State()
	switch {
	case st.Connected:
		return Status{Connected: true, Since: st.Since.Unix()}
	case st.Err != nil:
		return Status{Error: st.Err.Error()}
	}
	if d := (&Desired{}); json.Unmarshal(r.lastRaw, d) == nil && d.Relay == nil {
		return Status{Error: "no relay known yet"}
	}
	return Status{Error: "connecting"}
}

// writeStatus writes the status when it changed, and every StatusInterval
// so the agent can tell a live relay-client from a dead one.
func (r *Runner) writeStatus(st Status, force bool) {
	now := time.Now()
	if !force && st == r.lastStatus && now.Sub(r.lastWrite) < r.StatusInterval {
		return
	}
	out := st
	out.Updated = now.Unix()
	b, err := json.Marshal(&out)
	if err == nil {
		err = writeFileAtomic(filepath.Join(r.Dir, StatusFile), b)
	}
	if err != nil {
		if err.Error() != r.writeErr {
			r.log.WithError(err).Warn("writing the status failed")
			r.writeErr = err.Error()
		}
		return
	}
	r.writeErr = ""
	if st.Connected != r.lastStatus.Connected || st.Error != r.lastStatus.Error {
		r.log.WithFields(logrus.Fields{"connected": st.Connected, "error": st.Error}).Debug("status changed")
	}
	r.lastStatus, r.lastWrite = st, now
}
