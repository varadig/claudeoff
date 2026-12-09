// Package gitinfo egy munkakönyvtár git-állapotát gyűjti (remote, branch, commit, dirty, ahead/behind).
package gitinfo

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// scpLike: user@host:path (pl. git@github.com:owner/repo.git); a Windows-meghajtó (C:\) nem ilyen.
var scpLike = regexp.MustCompile(`^(?:([^@/]+)@)?([^:/\\]{2,}):(.+)$`)

// Remote egy normalizált remote URL.
type Remote struct {
	Key      string // projektazonosító, pl. github.com/varadig/claudeoff
	Host     string // kisbetűs host; helyi útvonalnál ""
	IsGitHub bool
	Safe     string // tárolható URL: jelszó/token nélkül
}

// ParseRemote normalizálja a remote URL-t. Hitelesítő adat (https://token@...) soha nem
// kerül a Key vagy Safe mezőbe, mert ezek a szerverre és a dashboardra is felkerülnek.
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
		// A GitHub kis/nagybetű-érzéketlen; az ssh-aliasokat (github.com-work) is egy kulcsra hozzuk.
		r.Key = "github.com/" + strings.ToLower(p)
	} else {
		r.Key = host + "/" + p
	}
	return r
}

// localRemote helyi útvonal vagy file:// remote: nincs host, a kulcs maga az útvonal.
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
