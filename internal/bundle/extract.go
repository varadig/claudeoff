package bundle

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Extracted holds the parts of an unpacked bundle in a temporary (staging) directory.
type Extracted struct {
	Root       string // staging root
	JSONL      string // <Root>/session/<id>.jsonl
	AuxDir     string // <Root>/session/<id>, "" if absent
	HistoryDir string // <Root>/history/<id>, "" if absent
	PatchDir   string // <Root>/patch, "" if absent
}

// Extract unpacks the bundle into the staging directory. Every entry is checked by classify
// (zip-slip protection), and the final path must also lie under the staging directory.
func Extract(r io.Reader, sessionID, staging string, maxUncompressed int64) (Extracted, error) {
	ex := Extracted{Root: staging}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return ex, fmt.Errorf("the bundle is not gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return ex, fmt.Errorf("invalid tar: %w", err)
		}
		kind, _, err := classify(hdr.Name, sessionID)
		if err != nil {
			return ex, err
		}
		dst := filepath.Join(staging, filepath.FromSlash(strings.TrimSuffix(hdr.Name, "/")))
		if rel, err := filepath.Rel(staging, dst); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return ex, fmt.Errorf("entry points outside the target directory: %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o700); err != nil {
				return ex, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				return ex, err
			}
			f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return ex, err
			}
			n, err := io.Copy(f, io.LimitReader(tr, maxUncompressed-total+1))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return ex, err
			}
			total += n
			if total > maxUncompressed {
				return ex, fmt.Errorf("the unpacked content is too large (> %d bytes)", maxUncompressed)
			}
			if !hdr.ModTime.IsZero() {
				os.Chtimes(dst, hdr.ModTime, hdr.ModTime)
			}
		default:
			return ex, fmt.Errorf("disallowed entry type: %q", hdr.Name)
		}
		switch kind {
		case KindSessionJSONL:
			ex.JSONL = dst
		case KindSessionAux:
			ex.AuxDir = filepath.Join(staging, "session", sessionID)
		case KindHistory:
			ex.HistoryDir = filepath.Join(staging, "history", sessionID)
		case KindPatch:
			ex.PatchDir = filepath.Join(staging, "patch")
		}
	}
	if ex.JSONL == "" {
		return ex, fmt.Errorf("the bundle is missing session/%s.jsonl", sessionID)
	}
	if !isDir(ex.AuxDir) {
		ex.AuxDir = ""
	}
	if !isDir(ex.HistoryDir) {
		ex.HistoryDir = ""
	}
	return ex, nil
}

func isDir(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
