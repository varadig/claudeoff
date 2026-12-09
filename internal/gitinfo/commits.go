package gitinfo

import (
	"context"
	"regexp"
)

var shaRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// HasCommit is true if the commit exists in the local repo (without fetching).
func HasCommit(ctx context.Context, dir, sha string) bool {
	if !shaRe.MatchString(sha) {
		return false
	}
	_, err := run(ctx, dir, "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// IsAncestor is true if a is an ancestor of b (or the same commit).
func IsAncestor(ctx context.Context, dir, a, b string) bool {
	if !shaRe.MatchString(a) || !shaRe.MatchString(b) {
		return false
	}
	_, err := run(ctx, dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}
