package bundle

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
)

// Info summarizes the bundle's content.
type Info struct {
	Files        int
	Uncompressed int64
	HasHistory   bool
	HasPatch     bool
}

// Validate reads through the bundle: only known, safely named regular files and directories
// may be in it, with exactly one session/<id>.jsonl. maxUncompressed protects against gzip bombs.
func Validate(r io.Reader, sessionID string, maxUncompressed int64) (Info, error) {
	var info Info
	gz, err := gzip.NewReader(r)
	if err != nil {
		return info, fmt.Errorf("the bundle is not gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	seen := map[string]bool{}
	hasJSONL := false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return info, fmt.Errorf("invalid tar: %w", err)
		}
		kind, rel, err := classify(hdr.Name, sessionID)
		if err != nil {
			return info, err
		}
		// The roots of session/, history/, patch/ and the <id>/ subdirectory may only be directories.
		if kind != KindSessionJSONL && rel == "" && hdr.Typeflag != tar.TypeDir {
			return info, fmt.Errorf("file where a directory is expected: %q", hdr.Name)
		}
		if seen[hdr.Name] {
			return info, fmt.Errorf("duplicate entry: %q", hdr.Name)
		}
		seen[hdr.Name] = true
		switch hdr.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
		default:
			return info, fmt.Errorf("disallowed entry type (%c): %q", hdr.Typeflag, hdr.Name)
		}
		if kind == KindSessionJSONL {
			hasJSONL = true
		}
		info.HasHistory = info.HasHistory || kind == KindHistory
		info.HasPatch = info.HasPatch || kind == KindPatch
		info.Files++
		n, err := io.Copy(io.Discard, io.LimitReader(tr, maxUncompressed-info.Uncompressed+1))
		if err != nil {
			return info, fmt.Errorf("invalid tar: %w", err)
		}
		info.Uncompressed += n
		if info.Uncompressed > maxUncompressed {
			return info, fmt.Errorf("the unpacked content is too large (> %d bytes)", maxUncompressed)
		}
	}
	if !hasJSONL {
		return info, fmt.Errorf("the bundle is missing session/%s.jsonl", sessionID)
	}
	return info, nil
}
