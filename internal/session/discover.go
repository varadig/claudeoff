package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ValidID is true if id is UUID-shaped. Only validated ids may be used in paths.
func ValidID(id string) bool { return uuidRe.MatchString(id) }

// File is a session on the local machine.
type File struct {
	ID         string
	ProjectDir string // ~/.claude/projects/<encoded-cwd>
	JSONL      string // <ProjectDir>/<ID>.jsonl
	AuxDir     string // <ProjectDir>/<ID>, empty if absent
	ModTime    time.Time
	Size       int64
}

// ClaudeHome is Claude Code's configuration directory: CLAUDE_CONFIG_DIR or ~/.claude.
func ClaudeHome() (string, error) {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude"), nil
}

// ProjectsDir is the directory containing the sessions.
func ProjectsDir(claudeHome string) string { return filepath.Join(claudeHome, "projects") }

// ProjectDirFor finds the project directory for cwd. It tries the cwd both in absolute and
// symlink-resolved form (macOS: /tmp → /private/tmp) and returns the first that exists;
// if neither exists, the encoding of the absolute form.
func ProjectDirFor(claudeHome, cwd string) (string, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	candidates := []string{abs}
	if real, err := filepath.EvalSymlinks(abs); err == nil && real != abs {
		candidates = append(candidates, real)
	}
	for _, c := range candidates {
		dir := filepath.Join(ProjectsDir(claudeHome), EncodeCwd(c))
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir, nil
		}
	}
	return filepath.Join(ProjectsDir(claudeHome), EncodeCwd(abs)), nil
}

// List returns the project directory's sessions, most recently modified first. A missing directory → empty list.
func List(projectDir string) ([]File, error) {
	entries, err := os.ReadDir(projectDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []File
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if !ok || e.IsDir() || !ValidID(id) {
			continue
		}
		f, err := stat(projectDir, id)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

// Find looks up the session with the given id across all project directories.
func Find(claudeHome, id string) (File, error) {
	if !ValidID(id) {
		return File{}, fmt.Errorf("érvénytelen session id: %q", id)
	}
	matches, err := filepath.Glob(filepath.Join(ProjectsDir(claudeHome), "*", id+".jsonl"))
	if err != nil {
		return File{}, err
	}
	if len(matches) == 0 {
		return File{}, fmt.Errorf("a(z) %s session nem található", id)
	}
	if len(matches) > 1 {
		return File{}, fmt.Errorf("a(z) %s session több projektmappában is szerepel: %v", id, matches)
	}
	return stat(filepath.Dir(matches[0]), id)
}

func stat(projectDir, id string) (File, error) {
	f := File{ID: id, ProjectDir: projectDir, JSONL: filepath.Join(projectDir, id+".jsonl")}
	st, err := os.Stat(f.JSONL)
	if err != nil {
		return File{}, err
	}
	f.ModTime, f.Size = st.ModTime(), st.Size()
	if aux := filepath.Join(projectDir, id); isDir(aux) {
		f.AuxDir = aux
	}
	return f, nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// ReadCustomTitle returns the title from <sessionId>/custom-title.json; "" on error or if absent.
func ReadCustomTitle(auxDir string) string {
	if auxDir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(auxDir, "custom-title.json"))
	if err != nil {
		return ""
	}
	var v struct {
		CustomTitle string `json:"customTitle"`
	}
	if json.Unmarshal(b, &v) != nil {
		return ""
	}
	return strings.TrimSpace(v.CustomTitle)
}
