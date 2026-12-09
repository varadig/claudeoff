package gitinfo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitEnv elszigeteli a teszteket a felhasználó git-konfigjától.
func gitEnv(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git nincs telepítve")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Teszt")
	t.Setenv("GIT_AUTHOR_EMAIL", "teszt@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "Teszt")
	t.Setenv("GIT_COMMITTER_EMAIL", "teszt@example.invalid")
}

// runGit egy git parancsot futtat a tesztben.
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func collect(t *testing.T, dir string) Info {
	t.Helper()
	i, err := Collect(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func TestCollectNotRepo(t *testing.T) {
	gitEnv(t)
	dir := filepath.Join(t.TempDir(), "plain dir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	i := collect(t, dir)
	if i.IsRepo || i.ProjectKey != "plain dir" {
		t.Errorf("got %+v", i)
	}
}

func TestCollectEmptyRepo(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	i := collect(t, dir)
	if !i.IsRepo || i.HasCommits || i.Branch != "main" || i.Dirty() {
		t.Errorf("got %+v", i)
	}
	writeFile(t, filepath.Join(dir, "új.txt"), "x")
	if i := collect(t, dir); i.DirtyCount != 1 {
		t.Errorf("untracked fájl: DirtyCount=%d", i.DirtyCount)
	}
}

func TestCollectWithUpstream(t *testing.T) {
	gitEnv(t)
	base := t.TempDir()
	bare := filepath.Join(base, "remote.git")
	work := filepath.Join(base, "work")
	runGit(t, base, "init", "-q", "--bare", "-b", "main", bare)
	runGit(t, base, "clone", "-q", bare, work)
	writeFile(t, filepath.Join(work, "a.txt"), "1")
	runGit(t, work, "add", ".")
	runGit(t, work, "commit", "-q", "-m", "első")
	runGit(t, work, "push", "-q", "-u", "origin", "main")

	i := collect(t, work)
	firstCommit := i.Commit
	if i.Upstream != "origin/main" || i.Ahead != 0 || i.Behind != 0 || i.Dirty() || i.IsGitHub || len(i.Commit) != 40 {
		t.Fatalf("tiszta, pusholt: %+v", i)
	}
	if i.Root == "" || i.ProjectKey == "" {
		t.Errorf("Root/ProjectKey üres: %+v", i)
	}

	// GitHub remote-ra állítva a tracking-adat helyben megmarad (nincs hálózati hívás).
	runGit(t, work, "remote", "set-url", "origin", "https://tok@github.com/Demo/Sample.git")
	writeFile(t, filepath.Join(work, "a.txt"), "2")
	runGit(t, work, "commit", "-q", "-am", "második")
	runGit(t, work, "mv", "a.txt", "b.txt")
	writeFile(t, filepath.Join(work, "c.txt"), "új")

	i = collect(t, work)
	if !i.IsGitHub || i.ProjectKey != "github.com/demo/sample" || i.RemoteURL != "https://github.com/Demo/Sample.git" {
		t.Errorf("GitHub remote: %+v", i)
	}
	if i.Ahead != 1 {
		t.Errorf("Ahead=%d, want 1", i.Ahead)
	}
	if i.DirtyCount != 2 { // átnevezés + untracked
		t.Errorf("DirtyCount=%d, want 2", i.DirtyCount)
	}

	first := firstCommit
	head := collect(t, work).Commit
	if !HasCommit(context.Background(), work, head) || HasCommit(context.Background(), work, strings.Repeat("a", 40)) || HasCommit(context.Background(), work, "--help") {
		t.Error("HasCommit")
	}
	if !IsAncestor(context.Background(), work, first, head) || IsAncestor(context.Background(), work, head, first) {
		t.Error("IsAncestor")
	}

	runGit(t, work, "checkout", "-q", "--detach")
	if i := collect(t, work); !i.Detached || i.Branch != "" {
		t.Errorf("detached: %+v", i)
	}
}

func TestParseStatusUpstreamGone(t *testing.T) {
	var i Info
	parseStatus([]byte("# branch.oid abc\x00# branch.head main\x00# branch.upstream origin/main\x00"), &i)
	if !i.UpstreamGone || i.Ahead != 0 {
		t.Errorf("got %+v", i)
	}
	var j Info
	parseStatus([]byte("# branch.oid (initial)\x00# branch.head main\x00u UU N... x\x00"), &j)
	if j.HasCommits || j.DirtyCount != 1 {
		t.Errorf("got %+v", j)
	}
}
