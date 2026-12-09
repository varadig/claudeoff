package bundle

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/session"
)

// InstallOptions are the parameters for placing a session.
type InstallOptions struct {
	ClaudeHome string
	ProjectDir string // ~/.claude/projects/<encoded target dir>
	SessionID  string
	Mapper     *session.PathMapper
	Force      bool
	Now        time.Time
}

// InstallResult describes what happened.
type InstallResult struct {
	JSONL          string
	Unchanged      bool     // the local session was byte-identical (or newer: see LocalNewer)
	LocalNewer     bool     // the local session extends the downloaded one; it was kept as is
	Backups        []string // the backups made with --force
	RewrittenLines int
	HistoryFiles   int
}

// ErrConflict: the local session differs from the downloaded one; without --force we do not overwrite it.
var ErrConflict = errors.New("the session already exists locally and differs from the downloaded one")

// Install places the unpacked bundle into the project directory: rewrites paths in the .jsonl files,
// and overwrites an existing, different session only with Force and after a .bak backup. It never deletes data.
func Install(ex Extracted, opt InstallOptions) (InstallResult, error) {
	res := InstallResult{JSONL: filepath.Join(opt.ProjectDir, opt.SessionID+".jsonl")}
	if !session.ValidID(opt.SessionID) {
		return res, fmt.Errorf("invalid session id")
	}

	// 1. Rewrite inside the staging directory.
	n, err := rewriteFile(ex.JSONL, opt.Mapper)
	if err != nil {
		return res, err
	}
	res.RewrittenLines = n
	if ex.AuxDir != "" {
		err := filepath.WalkDir(ex.AuxDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
				return err
			}
			_, err = rewriteFile(p, opt.Mapper)
			return err
		})
		if err != nil {
			return res, err
		}
	}

	// 2. Conflict handling.
	auxDst := filepath.Join(opt.ProjectDir, opt.SessionID)
	if _, err := os.Stat(res.JSONL); err == nil {
		same, err := sameFile(res.JSONL, ex.JSONL)
		if err != nil {
			return res, err
		}
		newer := false
		if !same {
			if newer, err = extends(res.JSONL, ex.JSONL); err != nil {
				return res, err
			}
		}
		if same {
			res.Unchanged = true
		} else if newer {
			// Typical right after exiting Claude Code: the background push has not reached the server yet.
			res.Unchanged, res.LocalNewer = true, true
		} else if !opt.Force {
			return res, ErrConflict
		} else {
			suffix := ".bak-" + opt.Now.Format("20060102-150405")
			for _, p := range []string{res.JSONL, auxDst} {
				if _, err := os.Stat(p); err == nil {
					if err := os.Rename(p, p+suffix); err != nil {
						return res, err
					}
					res.Backups = append(res.Backups, p+suffix)
				}
			}
		}
	}

	// 3. Placement (copy + atomic rename; staging may be on a different volume).
	if err := os.MkdirAll(opt.ProjectDir, 0o700); err != nil {
		return res, err
	}
	if !res.Unchanged {
		if err := copyFile(ex.JSONL, res.JSONL); err != nil {
			return res, err
		}
	}
	if ex.AuxDir != "" {
		if _, err := copyTree(ex.AuxDir, auxDst, !res.Unchanged); err != nil {
			return res, err
		}
	}
	// 4. Rewind data: only missing files are added, existing ones are never overwritten.
	if ex.HistoryDir != "" {
		n, err := copyTree(ex.HistoryDir, filepath.Join(opt.ClaudeHome, "file-history", opt.SessionID), false)
		if err != nil {
			return res, err
		}
		res.HistoryFiles = n
	}
	return res, nil
}

func rewriteFile(p string, m *session.PathMapper) (int, error) {
	in, err := os.Open(p)
	if err != nil {
		return 0, err
	}
	tmp := p + ".rewrite"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		in.Close()
		return 0, err
	}
	n, err := session.RewriteLines(in, out, m)
	in.Close()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return 0, err
	}
	return n, os.Rename(tmp, p)
}

func sameFile(a, b string) (bool, error) {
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
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	ba, bb := make([]byte, 64*1024), make([]byte, 64*1024)
	for {
		na, ea := io.ReadFull(fa, ba)
		nb, eb := io.ReadFull(fb, bb)
		if !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		if ea != nil || eb != nil {
			return errors.Is(ea, io.EOF) || errors.Is(ea, io.ErrUnexpectedEOF), nil
		}
	}
}

// extends reports whether local starts with exactly the bytes of downloaded and is longer, i.e. the
// session was only continued locally after the pushed state; nothing would be lost by keeping it.
func extends(local, downloaded string) (bool, error) {
	sl, err := os.Stat(local)
	if err != nil {
		return false, err
	}
	sd, err := os.Stat(downloaded)
	if err != nil {
		return false, err
	}
	if sl.Size() <= sd.Size() {
		return false, nil
	}
	fl, err := os.Open(local)
	if err != nil {
		return false, err
	}
	defer fl.Close()
	fd, err := os.Open(downloaded)
	if err != nil {
		return false, err
	}
	defer fd.Close()
	bl, bd := make([]byte, 64*1024), make([]byte, 64*1024)
	for {
		nd, ed := io.ReadFull(fd, bd)
		if _, err := io.ReadFull(fl, bl[:nd]); err != nil && nd > 0 {
			return false, nil
		}
		if !bytes.Equal(bl[:nd], bd[:nd]) {
			return false, nil
		}
		if ed != nil {
			return true, nil
		}
	}
}

// copyFile copies to a temp file, then renames, so an interrupted copy never leaves a truncated session.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, _ := in.Stat()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".claudeoff-*")
	if err != nil {
		return err
	}
	_, err = io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if st != nil {
		os.Chtimes(tmp.Name(), st.ModTime(), st.ModTime())
	}
	return os.Rename(tmp.Name(), dst)
}

// copyTree copies the src tree under dst; with overwrite=false existing files are skipped.
func copyTree(src, dst string, overwrite bool) (int, error) {
	copied := 0
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if _, err := os.Stat(target); err == nil && !overwrite {
			return nil
		}
		copied++
		return copyFile(p, target)
	})
	return copied, err
}
