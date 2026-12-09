package web

import (
	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/selfupdate"
	"github.com/varadig/claudeoff/internal/version"
)

// serverOlderThan returns the newest CLI version among the active machines if it is newer than this
// server ("" otherwise). The server never asks the internet; the machines tell it what they run.
func serverOlderThan(ds []protocol.Device) string {
	cur, ok := selfupdate.ParseVersion(version.Version)
	if !ok {
		return ""
	}
	newest, best := "", cur
	for _, d := range ds {
		if d.RevokedAt != nil {
			continue
		}
		if v, ok := selfupdate.ParseVersion(d.ClientVersion); ok && selfupdate.Compare(v, best) > 0 {
			newest, best = d.ClientVersion, v
		}
	}
	return newest
}
