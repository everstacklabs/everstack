package credentials

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const (
	credDir  = ".config/everstack"
	credFile = "credentials"
)

// Token holds the stored auth credential for a named context.
type Token struct {
	// AccessToken is a Bearer JWT (from device-auth) or empty when using API key auth.
	AccessToken string `json:"access_token,omitempty"`
	// APIKey is a raw API key (x-mf-api-key). Only set when using --api-key login path.
	APIKey string `json:"api_key,omitempty"`
	// OrgID and UserID are cached from the exchange response for display purposes.
	OrgID  string `json:"org_id,omitempty"`
	OrgSlug string `json:"org_slug,omitempty"`
	UserID string `json:"user_id,omitempty"`
	Email  string `json:"email,omitempty"`
}

// IsEmpty returns true when the token carries no credential.
func (t *Token) IsEmpty() bool {
	return t.AccessToken == "" && t.APIKey == ""
}

type store struct {
	Contexts map[string]Token `json:"contexts"`
}

// Load reads the credential for the given context name. Returns an empty Token if not found.
func Load(contextName string) (Token, error) {
	s, err := readStore()
	if err != nil {
		return Token{}, err
	}
	return s.Contexts[contextName], nil
}

// Save writes the token for the given context name, atomically.
func Save(contextName string, t Token) error {
	s, err := readStore()
	if err != nil {
		return err
	}
	if s.Contexts == nil {
		s.Contexts = map[string]Token{}
	}
	s.Contexts[contextName] = t
	return writeStore(s)
}

// Delete removes the token for the given context name.
func Delete(contextName string) error {
	s, err := readStore()
	if err != nil {
		return err
	}
	delete(s.Contexts, contextName)
	return writeStore(s)
}

func path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, credDir, credFile), nil
}

func readStore() (store, error) {
	p, err := path()
	if err != nil {
		return store{}, err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return store{Contexts: map[string]Token{}}, nil
	}
	if err != nil {
		return store{}, fmt.Errorf("read credentials: %w", err)
	}
	var s store
	if err := json.Unmarshal(data, &s); err != nil {
		return store{}, fmt.Errorf("parse credentials: %w", err)
	}
	if s.Contexts == nil {
		s.Contexts = map[string]Token{}
	}
	return s, nil
}

func writeStore(s store) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("create credentials dir: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal credentials: %w", err)
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write credentials: %w", err)
	}
	return os.Rename(tmp, p)
}
