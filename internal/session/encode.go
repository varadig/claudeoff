// Package session a Claude Code session-fájlok felderítését és olvasását végzi.
package session

import (
	"strconv"
	"strings"
	"unicode/utf16"
)

// maxEncodedLen fölött a Claude Code csonkol és hash-utótagot fűz a névhez.
const maxEncodedLen = 200

// EncodeCwd a Claude Code projektmappa-nevét állítja elő egy abszolút útvonalból.
//
// A szabályt a docs/session-format.md rögzíti (próbával megerősítve, 2.1.329): minden nem
// [A-Za-z0-9] UTF-16 kódegység '-' lesz; 200 karakter fölött az első 200 karakter + '-' +
// az eredeti útvonal JS-stílusú hashCode-jának abszolút értéke base36-ban. Azért UTF-16
// egységenként, mert a Claude Code JavaScriptben fut, és ott a stringek így indexelődnek.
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

// jsHashCode a `h = (h << 5) - h + c; h |= 0` JS-idióma int32 túlcsordulással.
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
