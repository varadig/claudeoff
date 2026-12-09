// Package selfupdate replaces the running claudeoff binary with the latest GitHub release.
package selfupdate

import (
	"regexp"
	"strconv"
	"strings"
)

// Version is a parsed release version. Builds from `git describe` (v0.1.0-2-gabc1234[-dirty]) are
// "ahead" of their base tag.
type Version struct {
	Major, Minor, Patch int
	Pre                 string // release candidate label, e.g. "rc1"; empty for a final release
	Ahead               int    // commits since the tag, for development builds
}

var (
	describeRe = regexp.MustCompile(`^(.+)-(\d+)-g[0-9a-f]{4,}$`)
	semverRe   = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.]+))?$`)
)

// ParseVersion understands tags such as v1.2.3 and v1.2.3-rc1 and `git describe` output.
// Anything else ("dev", a bare commit hash) is not a version: ok is false.
func ParseVersion(s string) (v Version, ok bool) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "-dirty")
	if m := describeRe.FindStringSubmatch(s); m != nil {
		s = m[1]
		v.Ahead, _ = strconv.Atoi(m[2])
	}
	m := semverRe.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	v.Major, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	v.Pre = m[4]
	return v, true
}

// Compare orders the release part of two versions (Ahead is ignored): -1, 0 or 1.
// A pre-release sorts before the final release of the same number.
func Compare(a, b Version) int {
	for _, p := range [][2]int{{a.Major, b.Major}, {a.Minor, b.Minor}, {a.Patch, b.Patch}} {
		switch {
		case p[0] < p[1]:
			return -1
		case p[0] > p[1]:
			return 1
		}
	}
	switch {
	case a.Pre == b.Pre:
		return 0
	case a.Pre == "":
		return 1
	case b.Pre == "":
		return -1
	case a.Pre < b.Pre:
		return -1
	}
	return 1
}

// State is how the running build relates to a release.
type State int

const (
	// UpdateAvailable: the release is newer.
	UpdateAvailable State = iota
	// UpToDate: the running build is exactly the release.
	UpToDate
	// Newer: the running build is newer than the release (a development build or a newer release).
	Newer
	// Unknown: the running build has no version (a plain `go build`).
	Unknown
)

// Relate compares the running version string with a release tag.
func Relate(current, tag string) State {
	cur, ok := ParseVersion(current)
	rel, ok2 := ParseVersion(tag)
	if !ok || !ok2 {
		return Unknown
	}
	switch c := Compare(cur, rel); {
	case c < 0:
		return UpdateAvailable
	case c > 0 || cur.Ahead > 0:
		return Newer
	}
	return UpToDate
}
