// Package bundle writes, validates and (on pull) unpacks the handoff tar.gz bundle.
//
// Layout (always '/' separators, regardless of platform):
//
//	session/<id>.jsonl          the main transcript, byte-exact
//	session/<id>/...            the session's subdirectory (subagents, tool-results, custom-title.json)
//	history/<id>/...            ~/.claude/file-history/<id> (only with --with-history)
//	patch/...                   uncommitted changes (only with --with-patch)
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

// Kind is the kind of a bundle entry.
type Kind int

const (
	KindSessionJSONL Kind = iota + 1
	KindSessionAux
	KindHistory
	KindPatch
)

// classify checks and classifies an entry name. Only a clean, relative name without '..' and
// backslashes, with a known prefix, is allowed (zip-slip protection).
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
