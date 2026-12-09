// Package server is the claudeoffd entry point: configuration, subcommands, HTTP server.
package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// DefaultConfigPath is the location of the system-wide config.
const DefaultConfigPath = "/etc/claudeoff/server.toml"

// Config is the server settings (/etc/claudeoff/server.toml).
type Config struct {
	Listen            string `toml:"listen"`
	DataDir           string `toml:"data_dir"`
	RetentionDays     int    `toml:"retention_days"`
	MaxUploadMB       int64  `toml:"max_upload_mb"`
	MaxUnpackedMB     int64  `toml:"max_unpacked_mb"`
	DashboardPassword string `toml:"dashboard_password"`
	MDNS              bool   `toml:"mdns"`
	Enrollment        string `toml:"enrollment"` // off | window | open (see deploy/server.toml)
}

// Defaults are the default values. listen covers all interfaces, because the Pi's Caddy proxies from
// loopback and the CLI can also connect directly; the LAN filter checks every request.
func Defaults() Config {
	return Config{
		Listen:        ":7777",
		DataDir:       "/var/lib/claudeoff",
		RetentionDays: 90,
		MaxUploadMB:   512,
		MaxUnpackedMB: 4096,
		MDNS:          true,
		Enrollment:    "window",
	}
}

// LoadConfig loads the config. If the path was not given explicitly (explicit=false)
// and the file does not exist, it returns the defaults. An unknown key is an error (catches typos).
func LoadConfig(path string, explicit bool) (Config, error) {
	c := Defaults()
	md, err := toml.DecodeFile(path, &c)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("config (%s): %w", path, err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		keys := make([]string, len(und))
		for i, k := range und {
			keys[i] = k.String()
		}
		return c, fmt.Errorf("config (%s): unknown key: %s", path, strings.Join(keys, ", "))
	}
	return c, c.validate()
}

func (c Config) validate() error {
	switch {
	case c.DataDir == "":
		return errors.New("config: data_dir must not be empty")
	case c.MaxUploadMB < 1:
		return errors.New("config: max_upload_mb must be at least 1")
	case c.MaxUnpackedMB < c.MaxUploadMB:
		return errors.New("config: max_unpacked_mb must not be smaller than max_upload_mb")
	case c.Enrollment != "off" && c.Enrollment != "window" && c.Enrollment != "open":
		return errors.New(`config: enrollment must be "off", "window" or "open"`)
	case c.RetentionDays < 1:
		return errors.New("config: retention_days must be at least 1")
	}
	return nil
}

// applyEnv: CLAUDEOFF_LISTEN and CLAUDEOFF_DATA_DIR override the file (and flags override these).
func (c *Config) applyEnv() {
	if v := os.Getenv("CLAUDEOFF_LISTEN"); v != "" {
		c.Listen = v
	}
	if v := os.Getenv("CLAUDEOFF_DATA_DIR"); v != "" {
		c.DataDir = v
	}
}
