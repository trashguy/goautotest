package auth

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// StoredAuth represents the persisted auth state.
type StoredAuth struct {
	GitHubToken string `json:"github_token"`
	Scope       string `json:"scope,omitempty"`
	User        string `json:"user,omitempty"`
}

// configDir returns the goautotest config directory.
func configDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("getting home dir: %w", err)
	}
	return filepath.Join(home, ".config", "goautotest"), nil
}

// configPath returns the full path to the config file.
func configPath() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "auth.json"), nil
}

// SaveToken persists the GitHub token to disk.
func SaveToken(token string, scope string, user string) error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}

	auth := StoredAuth{
		GitHubToken: token,
		Scope:       scope,
		User:        user,
	}
	data, err := json.MarshalIndent(auth, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling auth: %w", err)
	}

	path, err := configPath()
	if err != nil {
		return err
	}

	// Write with restricted permissions (owner read/write only)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("writing auth file: %w", err)
	}

	return nil
}

// LoadToken reads the stored GitHub token.
func LoadToken() (*StoredAuth, error) {
	path, err := configPath()
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // not logged in
		}
		return nil, fmt.Errorf("reading auth file: %w", err)
	}

	var auth StoredAuth
	if err := json.Unmarshal(data, &auth); err != nil {
		return nil, fmt.Errorf("parsing auth file: %w", err)
	}

	return &auth, nil
}

// ClearToken removes the stored auth.
func ClearToken() error {
	path, err := configPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing auth file: %w", err)
	}
	return nil
}
