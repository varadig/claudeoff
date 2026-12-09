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

// Blocking is true for the ones where push asks for confirmation.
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
			Message: "The project is not a git repository: the code will not reach the other machine.",
			Hint:    "Create a repository (git init) and push it to GitHub, or copy the code over by hand.",
		}}
	}
	var out []Warning
	if !i.IsGitHub {
		msg := "There is no GitHub remote (origin): the code cannot be fetched from GitHub on the other machine."
		if i.RemoteURL != "" {
			msg = fmt.Sprintf("The origin is not GitHub (%s): check that the other machine can reach it.", i.RemoteURL)
		}
		out = append(out, Warning{Code: NoGitHubRemote, Message: msg,
			Hint: "Create a GitHub repository and set it up: git remote add origin <url> && git push -u origin <branch>."})
	}
	if i.Dirty() {
		out = append(out, Warning{Code: DirtyTree,
			Message: fmt.Sprintf("%d uncommitted changes: they will not reach the other machine.", i.DirtyCount),
			Hint:    "Commit and push them (git commit, git push) before continuing on the other machine."})
	}
	if w, ok := unpushed(i); ok {
		out = append(out, w)
	}
	return out
}

func unpushed(i gitinfo.Info) (Warning, bool) {
	hint := "Push the work: git push -u origin <branch>."
	switch {
	case !i.HasCommits:
		return Warning{}, false
	case i.Detached:
		return Warning{Code: Unpushed, Message: "Detached HEAD: the current commit is probably not on any pushed branch.",
			Hint: "Create a branch (git switch -c <name>) and push it."}, true
	case i.Upstream == "":
		return Warning{Code: Unpushed, Message: fmt.Sprintf("Branch %q has no upstream: it may not be pushed at all.", i.Branch), Hint: hint}, true
	case i.UpstreamGone:
		return Warning{Code: Unpushed, Message: fmt.Sprintf("The upstream branch (%s) no longer exists.", i.Upstream), Hint: hint}, true
	case i.Ahead > 0:
		return Warning{Code: Unpushed, Message: fmt.Sprintf("%d unpushed commits (compared to %s).", i.Ahead, i.Upstream), Hint: "Push: git push."}, true
	}
	return Warning{}, false
}

// Active warns about a running session.
func Active(reason string) Warning {
	return Warning{Code: SessionActive,
		Message: "The session is probably still running (" + reason + "): the uploaded state may be incomplete.",
		Hint:    "Exit Claude Code (/exit), then try again."}
}

// Version warns about a Claude Code version difference between source and target; nil when
// equal or unknown.
func Version(source, target string) *Warning {
	if source == "" || target == "" || source == target {
		return nil
	}
	return &Warning{Code: VersionMismatch,
		Message: fmt.Sprintf("Claude Code version mismatch: the session was made with %s, this machine runs %s.", source, target),
		Hint:    "It usually works; if resume fails, update both machines (claude update)."}
}
