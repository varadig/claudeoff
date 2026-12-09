package gitinfo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrNoGitBinary: git is not installed, so the state cannot be determined.
var ErrNoGitBinary = errors.New("a git nincs telepítve vagy nincs a PATH-on")

// Info is the git state of a working directory.
type Info struct {
	IsRepo       bool   `json:"is_repo"`
	Root         string `json:"root,omitempty"`
	ProjectKey   string `json:"project_key"` // normalized origin, otherwise the directory name
	RemoteURL    string `json:"remote_url,omitempty"`
	IsGitHub     bool   `json:"is_github"`
	Branch       string `json:"branch,omitempty"`
	Detached     bool   `json:"detached,omitempty"`
	Commit       string `json:"commit,omitempty"`
	HasCommits   bool   `json:"has_commits"`
	DirtyCount   int    `json:"dirty_count"` // modified + new (not ignored) files
	Upstream     string `json:"upstream,omitempty"`
	UpstreamGone bool   `json:"upstream_gone,omitempty"`
	Ahead        int    `json:"ahead"`
	Behind       int    `json:"behind"`
}

// Dirty is true if there are uncommitted changes.
func (i Info) Dirty() bool { return i.DirtyCount > 0 }

// Collect gathers the git state of dir. Not a repo → IsRepo=false, not an error.
// It uses no network (no fetch); ahead/behind is relative to the local remote-tracking branch.
func Collect(ctx context.Context, dir string) (Info, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return Info{}, ErrNoGitBinary
	}
	info := Info{ProjectKey: filepath.Base(filepath.Clean(dir))}
	top, err := run(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return info, nil // not a git repo
		}
		return info, err
	}
	info.IsRepo = true
	info.Root = filepath.FromSlash(strings.TrimSpace(string(top)))
	info.ProjectKey = filepath.Base(info.Root)

	st, err := run(ctx, info.Root, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=normal")
	if err != nil {
		return info, fmt.Errorf("git status: %w", err)
	}
	parseStatus(st, &info)

	if out, err := run(ctx, info.Root, "remote", "get-url", "origin"); err == nil {
		r := ParseRemote(string(out))
		info.RemoteURL, info.IsGitHub = r.Safe, r.IsGitHub
		if r.Key != "" {
			info.ProjectKey = r.Key
		}
	}
	return info, nil
}

// parseStatus parses the output of `git status --porcelain=v2 --branch -z`.
func parseStatus(out []byte, info *Info) {
	recs := bytes.Split(out, []byte{0})
	hasAB := false
	for i := 0; i < len(recs); i++ {
		rec := string(recs[i])
		switch {
		case rec == "":
		case strings.HasPrefix(rec, "# branch.oid "):
			oid := strings.TrimPrefix(rec, "# branch.oid ")
			if oid != "(initial)" {
				info.Commit, info.HasCommits = oid, true
			}
		case strings.HasPrefix(rec, "# branch.head "):
			head := strings.TrimPrefix(rec, "# branch.head ")
			if head == "(detached)" {
				info.Detached = true
			} else {
				info.Branch = head
			}
		case strings.HasPrefix(rec, "# branch.upstream "):
			info.Upstream = strings.TrimPrefix(rec, "# branch.upstream ")
		case strings.HasPrefix(rec, "# branch.ab "):
			hasAB = true
			for _, f := range strings.Fields(strings.TrimPrefix(rec, "# branch.ab ")) {
				n, _ := strconv.Atoi(f[1:])
				if f[0] == '+' {
					info.Ahead = n
				} else {
					info.Behind = n
				}
			}
		case strings.HasPrefix(rec, "#"):
		case strings.HasPrefix(rec, "2 "):
			info.DirtyCount++
			i++ // for a rename the next NUL field is the original path
		case rec[0] == '1' || rec[0] == 'u' || rec[0] == '?':
			info.DirtyCount++
		}
	}
	info.UpstreamGone = info.Upstream != "" && !hasAB
}

func run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// GIT_OPTIONAL_LOCKS=0: status must not write an index lock, because Claude Code may be working in the repo.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd.Output()
}
