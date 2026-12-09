package bundle

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/varadig/claudeoff/internal/session"
)

// Options are the optional parts of the bundle.
type Options struct {
	HistoryDir string            // ~/.claude/file-history/<id>, if it should be transferred
	Patch      map[string][]byte // patch/<name> → content
}

// Write writes the session as tar.gz. Symlinks and special files are skipped,
// because they would be meaningless on the target machine (and are zip-slip hazards).
func Write(w io.Writer, f session.File, opt Options) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := addFile(tw, f.JSONL, sessionPrefix+f.ID+".jsonl"); err != nil {
		return err
	}
	if f.AuxDir != "" {
		if err := addTree(tw, f.AuxDir, sessionPrefix+f.ID); err != nil {
			return err
		}
	}
	if opt.HistoryDir != "" {
		if err := addTree(tw, opt.HistoryDir, historyPrefix+f.ID); err != nil {
			return err
		}
	}
	for name, data := range opt.Patch {
		hdr := &tar.Header{Name: patchPrefix + name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if _, err := tw.Write(data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func addTree(tw *tar.Writer, root, prefix string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name := prefix
		if rel != "." {
			name = prefix + "/" + filepath.ToSlash(rel)
		}
		switch {
		case d.IsDir():
			info, err := d.Info()
			if err != nil {
				return err
			}
			return tw.WriteHeader(&tar.Header{Name: name + "/", Mode: 0o700, ModTime: info.ModTime(), Typeflag: tar.TypeDir})
		case d.Type().IsRegular():
			return addFile(tw, p, name)
		}
		return nil
	})
}

func addFile(tw *tar.Writer, src, name string) error {
	fh, err := os.Open(src)
	if err != nil {
		return err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return err
	}
	hdr := &tar.Header{Name: strings.TrimPrefix(name, "/"), Mode: 0o600, Size: st.Size(), ModTime: st.ModTime(), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	// Copy exactly the size given in the header: if the file grows meanwhile (Claude is running),
	// the tar stays consistent.
	_, err = io.CopyN(tw, fh, st.Size())
	return err
}
