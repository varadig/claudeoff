// Package session discovers and reads Claude Code session files.
package session

import (
	"strconv"
	"strings"
	"unicode/utf16"
)

// Above maxEncodedLen Claude Code truncates and appends a hash suffix to the name.
const maxEncodedLen = 200

// EncodeCwd produces Claude Code's project directory name from an absolute path.
//
// The rule is recorded in docs/session-format.md (confirmed by experiment, 2.1.329): every
// non-[A-Za-z0-9] UTF-16 code unit becomes '-'; above 200 characters, the first 200 characters + '-' +
// the absolute value of the original path's JS-style hashCode in base36. Per UTF-16
// unit because Claude Code runs on JavaScript, where strings are indexed that way.
func EncodeCwd(path string) string {
	units := utf16.Encode([]rune(path))
	var b strings.Builder
	b.Grow(len(units))
	for _, u := range units {
		if isASCIIAlnum(u) {
			b.WriteByte(byte(u))
		} else {
			b.WriteByte('-')
		}
	}
	s := b.String()
	if len(s) <= maxEncodedLen {
		return s
	}
	return s[:maxEncodedLen] + "-" + strconv.FormatInt(abs64(int64(jsHashCode(units))), 36)
}

func isASCIIAlnum(u uint16) bool {
	return (u >= '0' && u <= '9') || (u >= 'a' && u <= 'z') || (u >= 'A' && u <= 'Z')
}

// jsHashCode is the `h = (h << 5) - h + c; h |= 0` JS idiom with int32 overflow.
func jsHashCode(units []uint16) int32 {
	var h int32
	for _, u := range units {
		h = h*31 + int32(u)
	}
	return h
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
