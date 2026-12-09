// Package claudecfg edits Claude Code's settings.json without disturbing anything else in it.
package claudecfg

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Event is the Claude Code hook event claudeoff uses.
const Event = "SessionEnd"

// Marker identifies the hook entries we own: the command contains it.
const Marker = "hook session-end"

// kv is one member of a JSON object; objects are kept as ordered lists so that editing
// the file keeps the user's key order.
type kv struct {
	Key string
	Raw json.RawMessage
}

func parseObject(raw []byte) ([]kv, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var out []kv
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := t.(string)
		if !ok {
			return nil, errors.New("bad object key")
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, kv{key, v})
	}
	return out, nil
}

func encodeObject(members []kv) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(m.Key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(m.Raw)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func find(members []kv, key string) int {
	for i, m := range members {
		if m.Key == key {
			return i
		}
	}
	return -1
}

// Install adds a SessionEnd hook running command, unless one of ours is already there.
// It returns whether the file changed. A missing file is created. The previous file is
// copied to <path>.bak-<timestamp> first.
func Install(path, command string, now time.Time) (bool, error) {
	return edit(path, now, func(doc []kv) ([]kv, bool, error) {
		hooks, hi := []kv(nil), find(doc, "hooks")
		if hi >= 0 {
			var err error
			if hooks, err = parseObject(doc[hi].Raw); err != nil {
				return nil, false, fmt.Errorf(`"hooks" is not an object: %w`, err)
			}
		}
		var groups []json.RawMessage
		gi := find(hooks, Event)
		if gi >= 0 {
			if err := json.Unmarshal(hooks[gi].Raw, &groups); err != nil {
				return nil, false, fmt.Errorf(`"hooks.%s" is not an array: %w`, Event, err)
			}
		}
		for _, g := range groups {
			if containsOurs(g) {
				return doc, false, nil
			}
		}
		entry, _ := json.Marshal(map[string]any{"hooks": []any{map[string]any{
			"type": "command", "command": command, "timeout": 15,
		}}})
		groups = append(groups, entry)
		raw, _ := json.Marshal(groups)
		if gi >= 0 {
			hooks[gi].Raw = raw
		} else {
			hooks = append(hooks, kv{Event, raw})
		}
		if hi >= 0 {
			doc[hi].Raw = encodeObject(hooks)
		} else {
			doc = append(doc, kv{"hooks", encodeObject(hooks)})
		}
		return doc, true, nil
	})
}

// Remove deletes the hook entries we own; other hooks are left alone. It returns whether anything was removed.
func Remove(path string, now time.Time) (bool, error) {
	return edit(path, now, func(doc []kv) ([]kv, bool, error) {
		hi := find(doc, "hooks")
		if hi < 0 {
			return doc, false, nil
		}
		hooks, err := parseObject(doc[hi].Raw)
		if err != nil {
			return nil, false, fmt.Errorf(`"hooks" is not an object: %w`, err)
		}
		gi := find(hooks, Event)
		if gi < 0 {
			return doc, false, nil
		}
		var groups []json.RawMessage
		if err := json.Unmarshal(hooks[gi].Raw, &groups); err != nil {
			return nil, false, fmt.Errorf(`"hooks.%s" is not an array: %w`, Event, err)
		}
		var kept []json.RawMessage
		for _, g := range groups {
			if !containsOurs(g) {
				kept = append(kept, g)
			}
		}
		if len(kept) == len(groups) {
			return doc, false, nil
		}
		if len(kept) == 0 {
			hooks = append(hooks[:gi], hooks[gi+1:]...)
		} else {
			hooks[gi].Raw, _ = json.Marshal(kept)
		}
		if len(hooks) == 0 {
			doc = append(doc[:hi], doc[hi+1:]...)
		} else {
			doc[hi].Raw = encodeObject(hooks)
		}
		return doc, true, nil
	})
}

// Installed reports whether our hook is present.
func Installed(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	doc, err := parseObject(b)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	hi := find(doc, "hooks")
	if hi < 0 {
		return false, nil
	}
	hooks, err := parseObject(doc[hi].Raw)
	if err != nil {
		return false, err
	}
	gi := find(hooks, Event)
	if gi < 0 {
		return false, nil
	}
	var groups []json.RawMessage
	if json.Unmarshal(hooks[gi].Raw, &groups) != nil {
		return false, nil
	}
	for _, g := range groups {
		if containsOurs(g) {
			return true, nil
		}
	}
	return false, nil
}

func containsOurs(group json.RawMessage) bool {
	var g struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(group, &g) != nil {
		return false
	}
	for _, h := range g.Hooks {
		// The binary may be renamed or addressed by absolute path, so only the subcommand is matched.
		if strings.Contains(h.Command, Marker) {
			return true
		}
	}
	return false
}

// edit reads the settings file (empty document if missing), applies fn, and writes the result
// atomically with a backup when fn reports a change.
func edit(path string, now time.Time, fn func([]kv) ([]kv, bool, error)) (bool, error) {
	orig, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	doc := []kv{}
	if existed && len(bytes.TrimSpace(orig)) > 0 {
		if doc, err = parseObject(orig); err != nil {
			return false, fmt.Errorf("%s is not valid JSON, not touching it: %w", path, err)
		}
	}
	doc, changed, err := fn(doc)
	if err != nil || !changed {
		return false, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, encodeObject(doc), "", "  "); err != nil {
		return false, err
	}
	out.WriteByte('\n')
	if existed {
		if err := os.WriteFile(path+".bak-"+now.Format("20060102-150405"), orig, 0o600); err != nil {
			return false, err
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out.Bytes()); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	return true, os.Rename(tmp.Name(), path)
}
