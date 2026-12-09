package selfupdate

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// AliasName is the short command name that runs the same binary.
const AliasName = "cloff"

// AliasPath is where the alias lives: next to the binary, with the same extension.
func AliasPath(exe string) string {
	return filepath.Join(filepath.Dir(exe), AliasName+filepath.Ext(exe))
}

// AliasState describes what is at the alias path.
type AliasState int

const (
	AliasMissing AliasState = iota
	// AliasOurs: it is this binary (symlink to it, hard link, or an identical copy).
	AliasOurs
	// AliasStale: an older claudeoff binary; it can be refreshed.
	AliasStale
	// AliasForeign: something else is called cloff; never touched.
	AliasForeign
)

// CheckAlias classifies the file at AliasPath(exe).
func CheckAlias(exe string) (AliasState, error) {
	ap := AliasPath(exe)
	st, err := os.Lstat(ap)
	if os.IsNotExist(err) {
		return AliasMissing, nil
	}
	if err != nil {
		return AliasForeign, err
	}
	exeSt, err := os.Stat(exe)
	if err != nil {
		return AliasForeign, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		if target, err := os.Stat(ap); err == nil && os.SameFile(target, exeSt) {
			return AliasOurs, nil
		}
		return AliasForeign, nil
	}
	if os.SameFile(st, exeSt) {
		return AliasOurs, nil
	}
	if same, _ := sameContent(ap, exe); same {
		return AliasOurs, nil
	}
	if looksLikeClaudeoff(ap) {
		return AliasStale, nil
	}
	return AliasForeign, nil
}

// InstallAlias creates (or refreshes an older copy of) the alias. It returns how it was made:
// "symlink", "hard link" or "copy". A foreign file called cloff is never overwritten.
func InstallAlias(exe string) (string, error) {
	state, err := CheckAlias(exe)
	if err != nil {
		return "", err
	}
	switch state {
	case AliasOurs:
		return "already set up", nil
	case AliasForeign:
		return "", fmt.Errorf("%s exists and is not claudeoff; not touching it", AliasPath(exe))
	}
	ap := AliasPath(exe)
	aside := ap + ".old"
	if state == AliasStale {
		_ = os.Remove(aside)
		if err := os.Rename(ap, aside); err != nil {
			return "", err
		}
	}
	kind, err := link(exe, ap)
	if err != nil {
		if state == AliasStale {
			_ = os.Rename(aside, ap)
		}
		return "", err
	}
	return kind, nil
}

// RemoveAlias deletes the alias if it is ours (or an older claudeoff copy).
func RemoveAlias(exe string) (bool, error) {
	state, err := CheckAlias(exe)
	if err != nil {
		return false, err
	}
	switch state {
	case AliasMissing:
		return false, nil
	case AliasForeign:
		return false, fmt.Errorf("%s is not claudeoff; not removing it", AliasPath(exe))
	}
	return true, os.Remove(AliasPath(exe))
}

// refreshAlias runs after the binary was swapped: a copy or hard link of the previous binary is now
// stale and is replaced; a symlink follows the main name by itself; a foreign file is left alone.
func refreshAlias(exe, old string) (bool, error) {
	ap := AliasPath(exe)
	st, err := os.Lstat(ap)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return false, nil
	}
	oldSt, err := os.Stat(old)
	if err != nil {
		return false, nil
	}
	same, _ := sameContent(ap, old)
	if !os.SameFile(st, oldSt) && !same {
		return false, nil
	}
	aside := ap + ".old"
	_ = os.Remove(aside)
	if err := os.Rename(ap, aside); err != nil {
		return false, err
	}
	if _, err := link(exe, ap); err != nil {
		_ = os.Rename(aside, ap)
		return false, err
	}
	return true, nil
}

// link makes ap refer to exe: a relative symlink where possible, else a hard link, else a copy.
func link(exe, ap string) (string, error) {
	if runtime.GOOS != "windows" { // creating symlinks on Windows needs a privilege
		if err := os.Symlink(filepath.Base(exe), ap); err == nil {
			return "symlink", nil
		}
	}
	if err := os.Link(exe, ap); err == nil {
		return "hard link", nil
	}
	in, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(ap, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(ap)
		return "", err
	}
	return "copy", out.Close()
}

func sameContent(a, b string) (bool, error) {
	sa, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	sb, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	if sa.Size() != sb.Size() {
		return false, nil
	}
	ba, err := os.ReadFile(a)
	if err != nil {
		return false, err
	}
	bb, err := os.ReadFile(b)
	if err != nil {
		return false, err
	}
	return bytes.Equal(ba, bb), nil
}

// looksLikeClaudeoff runs `<path> version` and checks for our output; it tells an older copy of this
// program from an unrelated program that happens to be called cloff.
func looksLikeClaudeoff(path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "claudeoff ")
}
