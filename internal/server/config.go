// Package server a claudeoffd belépési pontja: konfiguráció, alparancsok, HTTP szerver.
package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// DefaultConfigPath a rendszerszintű konfig helye.
const DefaultConfigPath = "/etc/claudeoff/server.toml"

// Config a szerver beállításai (/etc/claudeoff/server.toml).
type Config struct {
	Listen            string `toml:"listen"`
	DataDir           string `toml:"data_dir"`
	RetentionDays     int    `toml:"retention_days"`
	MaxUploadMB       int64  `toml:"max_upload_mb"`
	MaxUnpackedMB     int64  `toml:"max_unpacked_mb"`
	DashboardPassword string `toml:"dashboard_password"`
	MDNS              bool   `toml:"mdns"`
}

// Defaults az alapértékek. A listen minden interfész, mert a Pi Caddy-ja a loopbackről
// proxyz, a CLI pedig közvetlenül is elérheti; a LAN-szűrő minden kérést ellenőriz.
func Defaults() Config {
	return Config{
		Listen:        ":7777",
		DataDir:       "/var/lib/claudeoff",
		RetentionDays: 90,
		MaxUploadMB:   512,
		MaxUnpackedMB: 4096,
		MDNS:          true,
	}
}

// LoadConfig betölti a konfigot. Ha a path nincs kifejezetten megadva (explicit=false)
// és a fájl nem létezik, az alapértékekkel tér vissza. Ismeretlen kulcs hiba (elírás ellen).
func LoadConfig(path string, explicit bool) (Config, error) {
	c := Defaults()
	md, err := toml.DecodeFile(path, &c)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("konfig (%s): %w", path, err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		keys := make([]string, len(und))
		for i, k := range und {
			keys[i] = k.String()
		}
		return c, fmt.Errorf("konfig (%s): ismeretlen kulcs: %s", path, strings.Join(keys, ", "))
	}
	return c, c.validate()
}

func (c Config) validate() error {
	switch {
	case c.DataDir == "":
		return errors.New("konfig: a data_dir nem lehet üres")
	case c.MaxUploadMB < 1:
		return errors.New("konfig: a max_upload_mb legalább 1")
	case c.MaxUnpackedMB < c.MaxUploadMB:
		return errors.New("konfig: a max_unpacked_mb nem lehet kisebb a max_upload_mb-nél")
	case c.RetentionDays < 1:
		return errors.New("konfig: a retention_days legalább 1")
	}
	return nil
}

// applyEnv: a CLAUDEOFF_LISTEN és CLAUDEOFF_DATA_DIR felülírja a fájlt (a flag pedig ezeket).
func (c *Config) applyEnv() {
	if v := os.Getenv("CLAUDEOFF_LISTEN"); v != "" {
		c.Listen = v
	}
	if v := os.Getenv("CLAUDEOFF_DATA_DIR"); v != "" {
		c.DataDir = v
	}
}
