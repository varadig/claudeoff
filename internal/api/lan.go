// Package api a claudeoffd HTTP API-ja (/api/v1): LAN-szűrő, token-hitelesítés, handlerek.
package api

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
)

// AllowedSource igaz a loopback, RFC1918, link-local és ULA címekre.
func AllowedSource(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()
}

// remoteAddr kizárólag a TCP kapcsolat címét nézi; az X-Forwarded-For és hasonló fejlécek
// szándékosan nem számítanak, mert azokat a kliens szabadon hamisíthatja.
func remoteAddr(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr(), true
}

// LANOnly minden nem helyi hálózatból érkező kérést 403-mal eldob.
func LANOnly(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := remoteAddr(r)
		if !ok || !AllowedSource(a) {
			log.Warn("nem helyi forrás elutasítva", "remote", r.RemoteAddr, "path", r.URL.Path)
			writeError(w, http.StatusForbidden, "csak a helyi hálózatról érhető el")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CheckListen hibát ad, ha a listen cím publikus IP-re bindelne. Az üres host és a
// 0.0.0.0 / :: megengedett (minden interfész), mert a LANOnly szűrő minden kérést ellenőriz.
func CheckListen(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("érvénytelen listen cím %q: %w", addr, err)
	}
	if host == "" {
		return nil
	}
	if host == "localhost" {
		return nil
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("a listen címben IP kell, nem hostnév: %q", host)
	}
	if a.IsUnspecified() || AllowedSource(a) {
		return nil
	}
	return fmt.Errorf("a %s publikus cím: a szerver csak helyi hálózati címre bindelhet", a)
}
