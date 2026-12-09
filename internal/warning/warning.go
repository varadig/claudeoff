// Package warning produces the warnings attached to a handoff (shared codes for CLI, server and dashboard).
package warning

import (
	"fmt"

	"github.com/varadig/claudeoff/internal/gitinfo"
)

// Code is a warning's stable identifier (the server stores it, the dashboard filters on it).
type Code string

const (
	NoGit           Code = "NO_GIT"
	NoGitHubRemote  Code = "NO_GITHUB_REMOTE"
	DirtyTree       Code = "DIRTY_TREE"
	Unpushed        Code = "UNPUSHED"
	SessionActive   Code = "SESSION_ACTIVE"
	VersionMismatch Code = "VERSION_MISMATCH"
)

// Warning is a warning: what the problem is and what the user should do.
type Warning struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

// Blocking is true for the ones where push asks for confirmation (spec 4.2/4).
func (w Warning) Blocking() bool {
	switch w.Code {
	case NoGit, NoGitHubRemote, DirtyTree, Unpushed:
		return true
	}
	return false
}

// FromGit returns the warnings derived from the git state, ordered by severity.
func FromGit(i gitinfo.Info) []Warning {
	if !i.IsRepo {
		return []Warning{{
			Code:    NoGit,
			Message: "A projekt nem git repó: a kód nem fog átjönni a másik gépre.",
			Hint:    "Hozz létre repót (git init), és tedd fel GitHubra, vagy másold át a kódot kézzel.",
		}}
	}
	var out []Warning
	if !i.IsGitHub {
		msg := "Nincs GitHub remote (origin): a kód nem érhető el a másik gépről GitHubon keresztül."
		if i.RemoteURL != "" {
			msg = fmt.Sprintf("Az origin nem GitHub (%s): ellenőrizd, hogy a másik gép eléri-e.", i.RemoteURL)
		}
		out = append(out, Warning{Code: NoGitHubRemote, Message: msg,
			Hint: "Hozz létre GitHub repót, és állítsd be: git remote add origin <url> && git push -u origin <branch>."})
	}
	if i.Dirty() {
		out = append(out, Warning{Code: DirtyTree,
			Message: fmt.Sprintf("%d commitolatlan változás van: ezek nem jutnak át a másik gépre.", i.DirtyCount),
			Hint:    "Commitold és pushold őket (git commit, git push), mielőtt a másik gépen folytatod."})
	}
	if w, ok := unpushed(i); ok {
		out = append(out, w)
	}
	return out
}

func unpushed(i gitinfo.Info) (Warning, bool) {
	hint := "Pushold a munkát: git push -u origin <branch>."
	switch {
	case !i.HasCommits:
		return Warning{}, false
	case i.Detached:
		return Warning{Code: Unpushed, Message: "Detached HEAD: a jelenlegi commit valószínűleg nincs egy pusholt ágon sem.",
			Hint: "Hozz létre ágat (git switch -c <név>), és pushold."}, true
	case i.Upstream == "":
		return Warning{Code: Unpushed, Message: fmt.Sprintf("A(z) %q ágnak nincs upstreamje: lehet, hogy egyáltalán nincs pusholva.", i.Branch), Hint: hint}, true
	case i.UpstreamGone:
		return Warning{Code: Unpushed, Message: fmt.Sprintf("Az upstream ág (%s) már nem létezik.", i.Upstream), Hint: hint}, true
	case i.Ahead > 0:
		return Warning{Code: Unpushed, Message: fmt.Sprintf("%d pusholatlan commit van (%s-hoz képest).", i.Ahead, i.Upstream), Hint: "Pushold: git push."}, true
	}
	return Warning{}, false
}

// Active warns about a running session.
func Active(reason string) Warning {
	return Warning{Code: SessionActive,
		Message: "A session valószínűleg még fut (" + reason + "): a feltöltött állapot hiányos lehet.",
		Hint:    "Lépj ki a Claude Code-ból (/exit), majd próbáld újra."}
}

// Version warns about a Claude Code version difference between source and target; nil when
// equal or unknown.
func Version(source, target string) *Warning {
	if source == "" || target == "" || source == target {
		return nil
	}
	return &Warning{Code: VersionMismatch,
		Message: fmt.Sprintf("Eltérő Claude Code verzió: a session %s-val készült, itt %s fut.", source, target),
		Hint:    "Általában működik; ha a resume hibát ad, frissítsd mindkét gépen (claude update)."}
}
