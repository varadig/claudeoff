package session

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"strings"
)

// PathMapper maps the source machine's project roots to the target directory.
type PathMapper struct {
	roots     []string // source roots, longest first (the most specific wins)
	target    string
	targetSep string
	targetWin bool
}

// NewPathMapper: sources are the source machine's roots (e.g. the handoff cwd and the session's first cwd),
// target is the target directory, targetWindows the target machine's path style.
func NewPathMapper(sources []string, target string, targetWindows bool) *PathMapper {
	m := &PathMapper{target: strings.TrimRight(target, `/\`), targetSep: "/", targetWin: targetWindows}
	if targetWindows {
		m.targetSep = `\`
	}
	seen := map[string]bool{}
	for _, s := range sources {
		s = strings.TrimRight(s, `/\`)
		if s != "" && !seen[s] {
			seen[s] = true
			m.roots = append(m.roots, s)
		}
	}
	sort.Slice(m.roots, func(i, j int) bool { return len(m.roots[i]) > len(m.roots[j]) })
	return m
}

func isWinPath(p string) bool {
	return len(p) >= 2 && p[1] == ':' || strings.HasPrefix(p, `\\`)
}

// Map maps path p to the target if it lies under one of the source roots; otherwise ok=false.
// For a Windows source the prefix match is case-insensitive (so is the file system).
func (m *PathMapper) Map(p string) (string, bool) {
	for _, root := range m.roots {
		if len(p) < len(root) {
			continue
		}
		head := p[:len(root)]
		match := head == root
		if !match && isWinPath(root) {
			match = strings.EqualFold(head, root)
		}
		if !match {
			continue
		}
		rest := p[len(root):]
		if rest != "" && rest[0] != '/' && rest[0] != '\\' {
			continue // e.g. /x/proj vs /x/project: not a segment boundary
		}
		rest = strings.TrimLeft(rest, `/\`)
		if rest == "" {
			return m.target, true
		}
		if isWinPath(root) {
			rest = strings.ReplaceAll(rest, `\`, "/")
		}
		parts := strings.Split(rest, "/")
		return m.target + m.targetSep + strings.Join(parts, m.targetSep), true
	}
	return p, false
}

// RewriteLines rewrites the known path fields line by line (cwd, relocatedCwd, trackingPath,
// backup.realParentDir, the keys of snapshot.trackedFileBackups). Untouched lines and the rest
// of each line's bytes stay unchanged; an unparseable line passes through as is.
// It returns the number of rewritten lines.
func RewriteLines(r io.Reader, w io.Writer, m *PathMapper) (int, error) {
	changed := 0
	err := ForEachLine(r, func(raw []byte) error {
		line := TrimEOL(raw)
		eol := raw[len(line):]
		out, ok := rewriteLine(line, m)
		if ok {
			changed++
			line = out
		}
		if _, err := w.Write(line); err != nil {
			return err
		}
		_, err := w.Write(eol)
		return err
	})
	return changed, err
}

var rewriteKeys = [][]byte{[]byte(`"cwd"`), []byte(`"relocatedCwd"`), []byte(`"trackingPath"`), []byte(`"backup"`), []byte(`"trackedFileBackups"`)}

func rewriteLine(line []byte, m *PathMapper) ([]byte, bool) {
	hit := false
	for _, k := range rewriteKeys {
		if bytes.Contains(line, k) {
			hit = true
			break
		}
	}
	if !hit {
		return nil, false
	}
	return editObject(line, func(key string, val []byte) ([]byte, bool) {
		switch key {
		case "cwd", "relocatedCwd", "trackingPath":
			return mapStringValue(val, m)
		case "backup":
			return editObject(val, func(k string, v []byte) ([]byte, bool) {
				if k == "realParentDir" {
					return mapStringValue(v, m)
				}
				return nil, false
			})
		case "snapshot":
			return editObject(val, func(k string, v []byte) ([]byte, bool) {
				if k == "trackedFileBackups" {
					return mapObjectKeys(v, m)
				}
				return nil, false
			})
		}
		return nil, false
	})
}

// member is an object member with raw byte positions.
type member struct {
	key      string
	rawKey   []byte
	valStart int
	valEnd   int
}

// members returns the members of a JSON object with byte positions; nil if not an object or on error.
func members(obj []byte) []member {
	dec := json.NewDecoder(bytes.NewReader(obj))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	var out []member
	for dec.More() {
		keyStart := int(dec.InputOffset())
		kt, err := dec.Token()
		if err != nil {
			return nil
		}
		key, ok := kt.(string)
		if !ok {
			return nil
		}
		keyEnd := int(dec.InputOffset())
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil
		}
		end := int(dec.InputOffset())
		rk := bytes.TrimLeft(obj[keyStart:keyEnd], " \t\r\n,")
		out = append(out, member{key: key, rawKey: rk, valStart: end - len(raw), valEnd: end})
	}
	return out
}

// editObject replaces the values of the given members (back to front, so positions stay valid).
func editObject(obj []byte, fn func(key string, val []byte) ([]byte, bool)) ([]byte, bool) {
	ms := members(obj)
	if ms == nil {
		return nil, false
	}
	out := obj
	changed := false
	for i := len(ms) - 1; i >= 0; i-- {
		mem := ms[i]
		nv, ok := fn(mem.key, obj[mem.valStart:mem.valEnd])
		if !ok {
			continue
		}
		buf := make([]byte, 0, len(out)-(mem.valEnd-mem.valStart)+len(nv))
		buf = append(buf, out[:mem.valStart]...)
		buf = append(buf, nv...)
		buf = append(buf, out[mem.valEnd:]...)
		out, changed = buf, true
	}
	return out, changed
}

func mapStringValue(val []byte, m *PathMapper) ([]byte, bool) {
	var s string
	if json.Unmarshal(val, &s) != nil {
		return nil, false
	}
	ns, ok := m.Map(s)
	if !ok || ns == s {
		return nil, false
	}
	return encodeString(ns), true
}

// mapObjectKeys maps the object's keys (paths); the values stay raw.
func mapObjectKeys(obj []byte, m *PathMapper) ([]byte, bool) {
	ms := members(obj)
	if ms == nil {
		return nil, false
	}
	changed := false
	var b bytes.Buffer
	b.WriteByte('{')
	for i, mem := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		if nk, ok := m.Map(mem.key); ok && nk != mem.key {
			b.Write(encodeString(nk))
			changed = true
		} else {
			b.Write(mem.rawKey)
		}
		b.WriteByte(':')
		b.Write(obj[mem.valStart:mem.valEnd])
	}
	b.WriteByte('}')
	if !changed {
		return nil, false
	}
	return b.Bytes(), true
}

func encodeString(s string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return bytes.TrimRight(b.Bytes(), "\n")
}
