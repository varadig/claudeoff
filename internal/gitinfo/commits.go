package gitinfo

import (
	"context"
	"regexp"
)

var shaRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// HasCommit igaz, ha a commit megvan a helyi repóban (fetch nélkül).
func HasCommit(ctx context.Context, dir, sha string) bool {
	if !shaRe.MatchString(sha) {
		return false
	}
	_, err := run(ctx, dir, "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// IsAncestor igaz, ha a az b őse (vagy azonos vele).
func IsAncestor(ctx context.Context, dir, a, b string) bool {
	if !shaRe.MatchString(a) || !shaRe.MatchString(b) {
		return false
	}
	_, err := run(ctx, dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}
