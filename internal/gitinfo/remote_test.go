package gitinfo

import (
	"strings"
	"testing"
)

func TestParseRemote(t *testing.T) {
	tests := []struct {
		in       string
		key      string
		isGitHub bool
		safe     string
	}{
		{"git@github.com:varadig/claudeoff.git", "github.com/varadig/claudeoff", true, "git@github.com:varadig/claudeoff.git"},
		{"https://github.com/Varadig/ClaudeOff.git/", "github.com/varadig/claudeoff", true, "https://github.com/Varadig/ClaudeOff.git/"},
		{"https://ghp_SECRET@github.com/varadig/claudeoff", "github.com/varadig/claudeoff", true, "https://github.com/varadig/claudeoff"},
		{"https://user:pw@github.com/varadig/claudeoff.git", "github.com/varadig/claudeoff", true, "https://github.com/varadig/claudeoff.git"},
		{"ssh://git@github.com:22/varadig/claudeoff.git", "github.com/varadig/claudeoff", true, "ssh://git@github.com:22/varadig/claudeoff.git"},
		{"ssh://git@ssh.github.com:443/varadig/claudeoff.git", "github.com/varadig/claudeoff", true, "ssh://git@ssh.github.com:443/varadig/claudeoff.git"},
		{"git@github.com-work:Org/Repo.git", "github.com/org/repo", true, "git@github.com-work:Org/Repo.git"},
		{"git@gitlab.com:team/Proj.git", "gitlab.com/team/Proj", false, "git@gitlab.com:team/Proj.git"},
		{"https://bitbucket.org/team/proj", "bitbucket.org/team/proj", false, "https://bitbucket.org/team/proj"},
		{"/srv/git/proj.git", "/srv/git/proj", false, "/srv/git/proj.git"},
		{`C:\repos\proj.git`, "C:/repos/proj", false, `C:\repos\proj.git`},
		{"file:///srv/git/proj.git", "/srv/git/proj", false, "file:///srv/git/proj.git"},
		{"", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			r := ParseRemote(tt.in)
			if r.Key != tt.key || r.IsGitHub != tt.isGitHub || r.Safe != tt.safe {
				t.Errorf("ParseRemote(%q) = %+v; want key=%q github=%v safe=%q", tt.in, r, tt.key, tt.isGitHub, tt.safe)
			}
			for _, secret := range []string{"SECRET", "pw@"} {
				if strings.Contains(r.Key+r.Safe, secret) {
					t.Errorf("hitelesítő adat szivárgott: %+v", r)
				}
			}
		})
	}
}
