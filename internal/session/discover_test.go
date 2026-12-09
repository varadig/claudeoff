package session

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestValidID(t *testing.T) {
	for id, want := range map[string]bool{
		fixtureID:                                 true,
		"11111111-2222-4333-8444-55555555555":     false,
		"../11111111-2222-4333-8444-555555555555": false,
		"11111111-2222-4333-8444-555555555555/..": false,
		"": false,
	} {
		if ValidID(id) != want {
			t.Errorf("ValidID(%q) != %v", id, want)
		}
	}
}

func TestListAndFind(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "my proj")
	must(t, os.MkdirAll(cwd, 0o700))
	pdir, err := ProjectDirFor(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	// Missing directory: empty list, not an error.
	if l, err := List(pdir); err != nil || len(l) != 0 {
		t.Fatalf("List(empty) = %v, %v", l, err)
	}
	must(t, os.MkdirAll(pdir, 0o700))
	older := "22222222-2222-4333-8444-555555555555"
	newer := fixtureID
	write := func(name string, mtime time.Time) {
		p := filepath.Join(pdir, name)
		must(t, os.WriteFile(p, []byte("{}\n"), 0o600))
		must(t, os.Chtimes(p, mtime, mtime))
	}
	now := time.Now()
	write(older+".jsonl", now.Add(-time.Hour))
	write(newer+".jsonl", now)
	write("not-a-uuid.jsonl", now)
	write("notes.txt", now)
	must(t, os.Mkdir(filepath.Join(pdir, newer), 0o700))
	must(t, os.Mkdir(filepath.Join(pdir, "memory"), 0o700))

	l, err := List(pdir)
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 2 || l[0].ID != newer || l[1].ID != older {
		t.Fatalf("List order/filtering wrong: %+v", l)
	}
	if l[0].AuxDir == "" || l[1].AuxDir != "" {
		t.Errorf("AuxDir: %q, %q", l[0].AuxDir, l[1].AuxDir)
	}

	f, err := Find(home, older)
	if err != nil || f.JSONL != filepath.Join(pdir, older+".jsonl") {
		t.Errorf("Find = %+v, %v", f, err)
	}
	if _, err := Find(home, "33333333-2222-4333-8444-555555555555"); err == nil {
		t.Error("an error is expected for a nonexistent session")
	}
	if _, err := Find(home, "../../etc/passwd"); err == nil {
		t.Error("an error is expected for an invalid id")
	}
}

func TestProjectDirForSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks may need a privilege")
	}
	home := t.TempDir()
	base := t.TempDir()
	real := filepath.Join(base, "real")
	link := filepath.Join(base, "link")
	must(t, os.Mkdir(real, 0o700))
	must(t, os.Symlink(real, link))
	realResolved, _ := filepath.EvalSymlinks(real)
	want := filepath.Join(ProjectsDir(home), EncodeCwd(realResolved))
	must(t, os.MkdirAll(want, 0o700))
	got, err := ProjectDirFor(home, link)
	if err != nil || got != want {
		t.Errorf("ProjectDirFor(link) = %q, %v; want %q", got, err, want)
	}
}

func TestClaudeHomeEnv(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/x/y")
	if h, _ := ClaudeHome(); h != "/x/y" {
		t.Errorf("ClaudeHome = %q", h)
	}
}
