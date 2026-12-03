package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Credentials are what the relay keeps after registering, in
// {DATA_DIR}/relay/credentials.json, so that a restart skips registration.
type Credentials struct {
	RelayID string `json:"relay_id"`
	Secret  string `json:"relay_secret"`
	// RegistrationTokenSHA256 identifies the token the secret was obtained
	// with. A different RELAY_TOKEN (a new compose file after a token
	// rotation) makes the relay register again.
	RegistrationTokenSHA256 string `json:"registration_token_sha256"`
}

func credentialsPath(dataDir string) string {
	return filepath.Join(dataDir, "relay", "credentials.json")
}

// TunnelKeyPath is the relay's tunnel key and certificate.
func TunnelKeyPath(dataDir string) string {
	return filepath.Join(dataDir, "relay", "tunnel.key")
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

func (c *Credentials) usableFor(cfg *Config) bool {
	if c == nil || c.RelayID != cfg.RelayID || c.Secret == "" {
		return false
	}
	return cfg.RelayToken == "" || c.RegistrationTokenSHA256 == tokenFingerprint(cfg.RelayToken)
}
