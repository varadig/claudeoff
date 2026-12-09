package selfupdate

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func aliasExe(t *testing.T, content string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "claudeoff"+filepath.Ext(map[bool]string{true: "x.exe", false: "x"}[runtime.GOOS == "windows"]))
	if err := os.WriteFile(exe, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestAliasInstallStatusRemove(t *testing.T) {
	exe := aliasExe(t, "binary")
	if st, _ := CheckAlias(exe); st != AliasMissing {
		t.Fatalf("state = %v, want missing", st)
	}
	kind, err := InstallAlias(exe)
	if err != nil || kind == "" || kind == "already set up" {
		t.Fatalf("install = %q, %v", kind, err)
	}
	if st, _ := CheckAlias(exe); st != AliasOurs {
		t.Fatalf("state = %v, want ours", st)
	}
	if kind, err := InstallAlias(exe); err != nil || kind != "already set up" {
		t.Fatalf("second install = %q, %v", kind, err)
	}
	if got := read(t, AliasPath(exe)); got != "binary" {
		t.Fatalf("alias content = %q", got)
	}
	if removed, err := RemoveAlias(exe); err != nil || !removed {
		t.Fatalf("remove = %v, %v", removed, err)
	}
	if removed, _ := RemoveAlias(exe); removed {
		t.Fatal("second remove reported removal")
	}
}

func TestAliasForeignIsUntouched(t *testing.T) {
	exe := aliasExe(t, "binary")
	ap := AliasPath(exe)
	if err := os.WriteFile(ap, []byte("something else"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallAlias(exe); err == nil {
		t.Fatal("install over a foreign file succeeded")
	}
	if _, err := RemoveAlias(exe); err == nil {
		t.Fatal("remove of a foreign file succeeded")
	}
	if got := read(t, ap); got != "something else" {
		t.Fatalf("foreign file changed: %q", got)
	}
}

func TestRefreshAliasReplacesCopyOfOldBinary(t *testing.T) {
	exe := aliasExe(t, "old")
	old := exe + ".old"
	if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	ap := AliasPath(exe)
	if err := os.WriteFile(ap, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	done, err := refreshAlias(exe, old)
	if err != nil || !done {
		t.Fatalf("refresh = %v, %v", done, err)
	}
	if got := read(t, ap); got != "new" {
		t.Fatalf("alias content = %q, want new", got)
	}
}

func TestRefreshAliasLeavesForeignAndMissing(t *testing.T) {
	exe := aliasExe(t, "old")
	old := exe + ".old"
	if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if done, err := refreshAlias(exe, old); done || err != nil {
		t.Fatalf("missing alias: %v, %v", done, err)
	}
	ap := AliasPath(exe)
	if err := os.WriteFile(ap, []byte("other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if done, _ := refreshAlias(exe, old); done {
		t.Fatal("foreign alias was replaced")
	}
	if got := read(t, ap); got != "other" {
		t.Fatalf("foreign changed: %q", got)
	}
}
