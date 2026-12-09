// Package api is the claudeoffd HTTP API (/api/v1): LAN filter, token auth, handlers.
package api

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
)

// AllowedSource is true for loopback, RFC1918, link-local and ULA addresses.
func AllowedSource(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()
}

// remoteAddr looks only at the TCP connection's address; X-Forwarded-For and similar headers
// deliberately do not count, because the client can forge them freely.
func remoteAddr(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr(), true
}

// LANOnly rejects every request not coming from the local network with 403.
func LANOnly(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := remoteAddr(r)
		if !ok || !AllowedSource(a) {
			log.Warn("non-local source rejected", "remote", r.RemoteAddr, "path", r.URL.Path)
			writeError(w, http.StatusForbidden, "reachable from the local network only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CheckListen returns an error if the listen address would bind to a public IP. An empty host and
// 0.0.0.0 / :: are allowed (all interfaces), because the LANOnly filter checks every request.
func CheckListen(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if host == "" {
		return nil
	}
	if host == "localhost" {
		return nil
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("the listen address needs an IP, not a hostname: %q", host)
	}
	if a.IsUnspecified() || AllowedSource(a) {
		return nil
	}
	return fmt.Errorf("%s is a public address: the server may only bind to a local-network address", a)
}
