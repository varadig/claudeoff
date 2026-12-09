// Package gitinfo collects the git state of a working directory (remote, branch, commit, dirty, ahead/behind).
package gitinfo

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// scpLike: user@host:path (e.g. git@github.com:owner/repo.git); a Windows drive (C:\) is not one.
var scpLike = regexp.MustCompile(`^(?:([^@/]+)@)?([^:/\\]{2,}):(.+)$`)

// Remote is a normalized remote URL.
type Remote struct {
	Key      string // project identifier, e.g. github.com/varadig/claudeoff
	Host     string // lowercase host; "" for a local path
	IsGitHub bool
	Safe     string // storable URL: without password/token
}

// ParseRemote normalizes the remote URL. Credentials (https://token@...) never end up
// in Key or Safe, because those are sent to the server and shown on the dashboard.
func ParseRemote(raw string) Remote {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Remote{}
	}
	var host, p, safe string
	if strings.HasPrefix(raw, "file://") {
		return localRemote(raw)
	}
	if u, err := url.Parse(raw); err == nil && len(u.Scheme) > 1 && u.Host != "" {
		host, p = u.Hostname(), u.Path
		if u.Scheme == "ssh" && u.User != nil {
			if _, hasPw := u.User.Password(); !hasPw {
				u.User = url.User(u.User.Username())
			} else {
				u.User = nil
			}
		} else {
			u.User = nil
		}
		safe = u.String()
	} else if m := scpLike.FindStringSubmatch(raw); m != nil {
		host, p, safe = m[2], m[3], raw
	} else {
		return localRemote(raw)
	}
	host = strings.ToLower(host)
	p = strings.Trim(p, "/")
	p = strings.TrimSuffix(p, ".git")
	p = path.Clean("/" + p)[1:]
	r := Remote{Host: host, IsGitHub: isGitHubHost(host), Safe: safe}
	if r.IsGitHub {
		// GitHub is case-insensitive; ssh aliases (github.com-work) are mapped to the same key.
		r.Key = "github.com/" + strings.ToLower(p)
	} else {
		r.Key = host + "/" + p
	}
	return r
}

// localRemote is a local path or file:// remote: there is no host, the key is the path itself.
func localRemote(raw string) Remote {
	local := strings.ReplaceAll(strings.TrimPrefix(raw, "file://"), `\`, "/")
	return Remote{Key: strings.TrimSuffix(strings.TrimRight(local, "/"), ".git"), Safe: raw}
}

func isGitHubHost(h string) bool {
	switch h {
	case "github.com", "www.github.com", "ssh.github.com":
		return true
	}
	// Gyakori ~/.ssh/config alias: Host github.com-work
	return strings.HasPrefix(h, "github.com-")
}
