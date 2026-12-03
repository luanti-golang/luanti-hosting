package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Credentials are what the agent keeps after registering, in
// {DATA_DIR}/agent/credentials.json, so that a restart skips registration.
type Credentials struct {
	AgentID string `json:"agent_id"`
	Secret  string `json:"agent_secret"`
	// RegistrationTokenSHA256 identifies the registration token the secret was
	// obtained with. A different AGENT_TOKEN (a new install command after a
	// token rotation) makes the agent register again.
	RegistrationTokenSHA256 string `json:"registration_token_sha256"`
}

func credentialsPath(dataDir string) string {
	return filepath.Join(dataDir, "agent", "credentials.json")
}

// TunnelKeyPath is the agent's tunnel key and certificate, created once the
// node is put behind a relay.
func TunnelKeyPath(dataDir string) string {
	return filepath.Join(dataDir, "agent", "tunnel.key")
}

func tokenFingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// LoadCredentials returns nil without error when no credentials are stored.
func LoadCredentials(dataDir string) (*Credentials, error) {
	b, err := os.ReadFile(credentialsPath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c := &Credentials{}
	if err = json.Unmarshal(b, c); err != nil {
		return nil, errors.New("corrupt credentials file: " + err.Error())
	}
	return c, nil
}

// SaveCredentials writes the file atomically and readable by its owner only.
func SaveCredentials(dataDir string, c *Credentials) error {
	p := credentialsPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".credentials-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(b); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// usableFor tells whether stored credentials belong to this configuration.
func (c *Credentials) usableFor(cfg *Config) bool {
	if c == nil || c.AgentID != cfg.AgentID || c.Secret == "" {
		return false
	}
	return cfg.AgentToken == "" || c.RegistrationTokenSHA256 == tokenFingerprint(cfg.AgentToken)
}
