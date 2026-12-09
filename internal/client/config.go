// Package client is the CLI-side configuration and API client.
package client

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/BurntSushi/toml"
)

// Config is the CLI settings. The token is a secret: the file is 0600, and it is never logged.
type Config struct {
	Server     string            `toml:"server"`
	Token      string            `toml:"token"`
	DeviceName string            `toml:"device_name"`
	Paths      map[string]string `toml:"paths"` // project key → local directory
}

// ConfigPath: %APPDATA%\claudeoff\config.toml on Windows, otherwise $XDG_CONFIG_HOME or
// ~/.config/claudeoff/config.toml (on macOS too, like most CLI tools).
func ConfigPath() (string, error) {
	if p := os.Getenv("CLAUDEOFF_CONFIG"); p != "" {
		return p, nil
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("APPDATA"); d != "" {
			return filepath.Join(d, "claudeoff", "config.toml"), nil
		}
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "claudeoff", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "claudeoff", "config.toml"), nil
}

// ErrNoConfig: there has been no login yet.
var ErrNoConfig = errors.New("nincs beállítva szerver: futtasd előbb a `claudeoff login <url> <token>` parancsot")

// LoadConfig loads the config.
func LoadConfig(path string) (Config, error) {
	var c Config
	_, err := toml.DecodeFile(path, &c)
	if errors.Is(err, fs.ErrNotExist) {
		return c, ErrNoConfig
	}
	if err != nil {
		return c, fmt.Errorf("konfig (%s): %w", path, err)
	}
	if c.Server == "" || c.Token == "" {
		return c, ErrNoConfig
	}
	return c, nil
}

// Save writes the config atomically with 0600 permissions.
func (c Config) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var buf bytes.Buffer
	buf.WriteString("# claudeoff CLI konfiguráció — a token titok, ne oszd meg.\n")
	if err := toml.NewEncoder(&buf).Encode(c); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
