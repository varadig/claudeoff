package web

import (
	"testing"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/version"
)

func TestServerOlderThan(t *testing.T) {
	old := version.Version
	defer func() { version.Version = old }()
	revoked := time.Now()
	ds := []protocol.Device{
		{Name: "a", ClientVersion: "v0.1.0"},
		{Name: "b", ClientVersion: "v0.3.0"},
		{Name: "c", ClientVersion: "v0.9.0", RevokedAt: &revoked},
		{Name: "d", ClientVersion: "garbage"},
	}
	version.Version = "v0.2.0"
	if got := serverOlderThan(ds); got != "v0.3.0" {
		t.Errorf("got %q", got)
	}
	version.Version = "v0.3.0"
	if got := serverOlderThan(ds); got != "" {
		t.Errorf("equal version: %q", got)
	}
	version.Version = "dev"
	if got := serverOlderThan(ds); got != "" {
		t.Errorf("dev build: %q", got)
	}
}
