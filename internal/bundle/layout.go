// Package bundle a handoff tar.gz csomagját írja, ellenőrzi és (pullnál) bontja ki.
//
// Elrendezés (mindig '/' elválasztó, platformtól függetlenül):
//
//	session/<id>.jsonl          a fő transcript, bájtra pontosan
//	session/<id>/...            a session alkönyvtára (subagents, tool-results, custom-title.json)
//	history/<id>/...            ~/.claude/file-history/<id> (csak --with-history)
//	patch/...                   commitolatlan változások (csak --with-patch)
package bundle

import (
	"fmt"
	"path"
	"strings"
)

const (
	sessionPrefix = "session/"
	historyPrefix = "history/"
	patchPrefix   = "patch/"
)

// Kind a bundle-bejegyzés fajtája.
type Kind int

const (
	KindSessionJSONL Kind = iota + 1
	KindSessionAux
	KindHistory
	KindPatch
)

// classify ellenőrzi és besorolja a bejegyzés nevét. Csak tiszta, relatív, '..'-t és
// backslasht nem tartalmazó, ismert előtagú név megengedett (zip-slip védelem).
func classify(name, sessionID string) (Kind, string, error) {
	n := strings.TrimSuffix(name, "/")
	if n == "" || strings.ContainsAny(n, "\\\x00:") || strings.HasPrefix(n, "/") || path.Clean(n) != n {
		return 0, "", fmt.Errorf("érvénytelen útvonal a csomagban: %q", name)
	}
	for _, seg := range strings.Split(n, "/") {
		if seg == ".." || seg == "." {
			return 0, "", fmt.Errorf("érvénytelen útvonal a csomagban: %q", name)
		}
	}
	switch {
	case n == strings.TrimSuffix(sessionPrefix, "/"):
		return KindSessionAux, "", nil
	case n == strings.TrimSuffix(historyPrefix, "/"):
		return KindHistory, "", nil
	case n == sessionPrefix+sessionID+".jsonl":
		return KindSessionJSONL, "", nil
	case n == sessionPrefix+sessionID:
		return KindSessionAux, "", nil
	case strings.HasPrefix(n, sessionPrefix+sessionID+"/"):
		return KindSessionAux, strings.TrimPrefix(n, sessionPrefix+sessionID+"/"), nil
	case n == historyPrefix+sessionID:
		return KindHistory, "", nil
	case strings.HasPrefix(n, historyPrefix+sessionID+"/"):
		return KindHistory, strings.TrimPrefix(n, historyPrefix+sessionID+"/"), nil
	case n == strings.TrimSuffix(patchPrefix, "/"):
		return KindPatch, "", nil
	case strings.HasPrefix(n, patchPrefix):
		return KindPatch, strings.TrimPrefix(n, patchPrefix), nil
	}
	return 0, "", fmt.Errorf("ismeretlen bejegyzés a csomagban: %q", name)
}
