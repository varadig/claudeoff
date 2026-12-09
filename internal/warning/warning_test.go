package warning

import (
	"reflect"
	"strings"
	"testing"

	"github.com/varadig/claudeoff/internal/gitinfo"
)

func codes(ws []Warning) []Code {
	out := []Code{}
	for _, w := range ws {
		out = append(out, w.Code)
	}
	return out
}

func TestFromGit(t *testing.T) {
	gh := gitinfo.Info{IsRepo: true, IsGitHub: true, HasCommits: true, Branch: "main", Upstream: "origin/main"}
	tests := []struct {
		name string
		in   gitinfo.Info
		want []Code
	}{
		{"nem repo", gitinfo.Info{}, []Code{NoGit}},
		{"minden rendben", gh, []Code{}},
		{"nincs origin", gitinfo.Info{IsRepo: true, HasCommits: true, Branch: "main", Upstream: "origin/main"}, []Code{NoGitHubRemote}},
		{"dirty", with(gh, func(i *gitinfo.Info) { i.DirtyCount = 3 }), []Code{DirtyTree}},
		{"ahead", with(gh, func(i *gitinfo.Info) { i.Ahead = 2 }), []Code{Unpushed}},
		{"nincs upstream", with(gh, func(i *gitinfo.Info) { i.Upstream = "" }), []Code{Unpushed}},
		{"upstream deleted", with(gh, func(i *gitinfo.Info) { i.UpstreamGone = true }), []Code{Unpushed}},
		{"detached", with(gh, func(i *gitinfo.Info) { i.Detached, i.Branch = true, "" }), []Code{Unpushed}},
		{"empty repo, no commit", with(gh, func(i *gitinfo.Info) { i.HasCommits, i.Upstream = false, "" }), []Code{}},
		{"behind alone is not a problem", with(gh, func(i *gitinfo.Info) { i.Behind = 5 }), []Code{}},
		{"minden egyszerre", gitinfo.Info{IsRepo: true, HasCommits: true, Branch: "x", RemoteURL: "git@gitlab.com:a/b.git", DirtyCount: 1},
			[]Code{NoGitHubRemote, DirtyTree, Unpushed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := FromGit(tt.in)
			if got := codes(ws); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			for _, w := range ws {
				if w.Message == "" || w.Hint == "" || !w.Blocking() {
					t.Errorf("incomplete warning or one that does not ask for confirmation: %+v", w)
				}
			}
		})
	}
}

func TestNonGitWarnings(t *testing.T) {
	a := Active("teszt ok")
	if a.Code != SessionActive || a.Blocking() || !strings.Contains(a.Message, "teszt ok") {
		t.Errorf("Active: %+v", a)
	}
	if Version("2.1.1", "2.1.1") != nil || Version("", "2.1.1") != nil {
		t.Error("no warning for equal or unknown versions")
	}
	if w := Version("2.1.318", "2.1.329"); w == nil || w.Code != VersionMismatch || w.Blocking() {
		t.Errorf("Version: %+v", w)
	}
}

func with(i gitinfo.Info, f func(*gitinfo.Info)) gitinfo.Info {
	f(&i)
	return i
}
