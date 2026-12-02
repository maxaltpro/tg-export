// Package config manages tg-export's on-disk configuration: the Telegram API
// credentials and the MTProto session (authorization key).
//
// Everything lives in one directory, by default $XDG_CONFIG_HOME/tg-export
// (~/.config/tg-export), overridable with TG_EXPORT_CONFIG_DIR or a flag.
// Files are created with 0600 permissions: the session grants full access
// to the Telegram account.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Environment variables.
const (
	EnvConfigDir = "TG_EXPORT_CONFIG_DIR"
	EnvAPIID     = "TG_API_ID"
	EnvAPIHash   = "TG_API_HASH"
)

const (
	configFile  = "config.json"
	sessionFile = "session.json"
)

// ErrNoCredentials means that API credentials are not configured.
var ErrNoCredentials = errors.New("telegram API credentials are not configured")

// Config is the persistent configuration.
type Config struct {
	APIID   int    `json:"api_id"`
	APIHash string `json:"api_hash"`
}

// Store is the configuration directory.
type Store struct {
	Dir string
}

// Open returns the configuration store at dir, or at the default location
// when dir is empty.
func Open(dir string) (*Store, error) {
	if dir == "" {
		dir = os.Getenv(EnvConfigDir)
	}
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, fmt.Errorf("locate config directory: %w", err)
		}
		dir = filepath.Join(base, "tg-export")
	}
	return &Store{Dir: dir}, nil
}

// SessionPath is the path of the MTProto session file.
func (s *Store) SessionPath() string { return filepath.Join(s.Dir, sessionFile) }

func (s *Store) configPath() string { return filepath.Join(s.Dir, configFile) }

// EnsureDir creates the configuration directory.
func (s *Store) EnsureDir() error {
	return os.MkdirAll(s.Dir, 0o700)
}

// Load reads the configuration. A missing file yields an empty Config.
func (s *Store) Load() (Config, error) {
	var c Config
	data, err := os.ReadFile(s.configPath())
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("parse %s: %w", s.configPath(), err)
	}
	return c, nil
}

// Save writes the configuration.
func (s *Store) Save(c Config) error {
	if err := s.EnsureDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.configPath(), append(data, '\n'), 0o600)
}

// Credentials returns API credentials, preferring environment variables over
// the configuration file.
func (s *Store) Credentials() (Config, error) {
	c, err := s.Load()
	if err != nil {
		return c, err
	}
	if v := strings.TrimSpace(os.Getenv(EnvAPIID)); v != "" {
		id, err := strconv.Atoi(v)
		if err != nil {
			return c, fmt.Errorf("%s: invalid number %q", EnvAPIID, v)
		}
		c.APIID = id
	}
	if v := strings.TrimSpace(os.Getenv(EnvAPIHash)); v != "" {
		c.APIHash = v
	}
	if c.APIID == 0 || c.APIHash == "" {
		return c, ErrNoCredentials
	}
	return c, nil
}

// RemoveSession deletes the session file.
func (s *Store) RemoveSession() error {
	err := os.Remove(s.SessionPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// HasSession reports whether a session file exists.
func (s *Store) HasSession() bool {
	st, err := os.Stat(s.SessionPath())
	return err == nil && st.Size() > 0
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
