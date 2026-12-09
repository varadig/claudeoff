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

// InstallOptions a session elhelyezésének paraméterei.
type InstallOptions struct {
	ClaudeHome string
	ProjectDir string // ~/.claude/projects/<kódolt célmappa>
	SessionID  string
	Mapper     *session.PathMapper
	Force      bool
	Now        time.Time
}

// InstallResult mi történt.
type InstallResult struct {
	JSONL          string
	Unchanged      bool     // a helyi session bájtra azonos volt
	Backups        []string // --force esetén a mentések
	RewrittenLines int
	HistoryFiles   int
}

// ErrConflict: a helyi session eltér a letöltöttől; --force nélkül nem írjuk felül.
var ErrConflict = errors.New("a session már létezik helyben, és eltér a letöltöttől")

// Install a kibontott csomagot a projektmappába helyezi: a .jsonl-ekben átírja az útvonalakat,
// meglévő, eltérő sessiont csak Force-szal és .bak mentés után ír felül. Adatot nem töröl.
func Install(ex Extracted, opt InstallOptions) (InstallResult, error) {
	res := InstallResult{JSONL: filepath.Join(opt.ProjectDir, opt.SessionID+".jsonl")}
	if !session.ValidID(opt.SessionID) {
		return res, fmt.Errorf("érvénytelen session id")
	}

	// 1. Átírás a staging mappán belül.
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

	// 2. Ütközés-kezelés.
	auxDst := filepath.Join(opt.ProjectDir, opt.SessionID)
	if _, err := os.Stat(res.JSONL); err == nil {
		same, err := sameFile(res.JSONL, ex.JSONL)
		if err != nil {
			return res, err
		}
		if same {
			res.Unchanged = true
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

	// 3. Elhelyezés (másolás + atomikus átnevezés; a staging más köteten is lehet).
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
	// 4. Rewind-adatok: csak a hiányzó fájlok kerülnek be, meglévőt soha nem írunk felül.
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

// copyFile ideiglenes fájlba másol, majd átnevez, hogy félbeszakadt másolás ne hagyjon csonka sessiont.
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

// copyTree a src fát dst alá másolja; overwrite=false esetén a meglévő fájlokat kihagyja.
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
