package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

var shaRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidSHA256 is true if s is a lowercase hex sha256. Only such values may be used in paths.
func ValidSHA256(s string) bool { return shaRe.MatchString(s) }

// ErrTooLarge: the upload exceeded the size limit.
var ErrTooLarge = errors.New("the upload is too large")

// ErrChecksum: the sha256 of the uploaded content differs from the expected one.
var ErrChecksum = errors.New("the sha256 checksum does not match")

// Blobs is a content-addressed file store: blobs/<sha256>. It stores the uploaded bundle unchanged.
type Blobs struct{ dir string }

// NewBlobs creates the blob directory.
func NewBlobs(dir string) (*Blobs, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Blobs{dir: dir}, nil
}

// Pending is a temporarily stored upload that is not yet committed.
type Pending struct {
	b      *Blobs
	tmp    string
	SHA256 string
	Size   int64
}

// Receive streams r into a temp file while hashing it; above maxBytes ErrTooLarge,
// on a different wantSHA ErrChecksum (and the temp file is deleted).
func (b *Blobs) Receive(r io.Reader, maxBytes int64, wantSHA string) (*Pending, error) {
	f, err := os.CreateTemp(b.dir, ".upload-*")
	if err != nil {
		return nil, err
	}
	p := &Pending{b: b, tmp: f.Name()}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, maxBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
	case n > maxBytes:
		err = ErrTooLarge
	case hex.EncodeToString(h.Sum(nil)) != wantSHA:
		err = ErrChecksum
	}
	if err != nil {
		os.Remove(p.tmp)
		return nil, err
	}
	p.SHA256, p.Size = wantSHA, n
	return p, nil
}

// Open opens the temp file for reading (e.g. for content validation).
func (p *Pending) Open() (*os.File, error) { return os.Open(p.tmp) }

// Commit moves it to its final place (blobs/<sha>); if an identical one exists, that one is kept.
func (p *Pending) Commit() error {
	dst := p.b.path(p.SHA256)
	if _, err := os.Stat(dst); err == nil {
		return os.Remove(p.tmp)
	}
	return os.Rename(p.tmp, dst)
}

// Discard drops the temp file.
func (p *Pending) Discard() { os.Remove(p.tmp) }

// Open opens the blob for reading.
func (b *Blobs) Open(sha string) (*os.File, error) {
	if !ValidSHA256(sha) {
		return nil, fmt.Errorf("invalid sha256: %q", sha)
	}
	f, err := os.Open(b.path(sha))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
}

// Exists is true if the blob is present.
func (b *Blobs) Exists(sha string) bool {
	if !ValidSHA256(sha) {
		return false
	}
	_, err := os.Stat(b.path(sha))
	return err == nil
}

// Remove deletes the blob; a missing file is not an error.
func (b *Blobs) Remove(sha string) error {
	if !ValidSHA256(sha) {
		return fmt.Errorf("invalid sha256: %q", sha)
	}
	if err := os.Remove(b.path(sha)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Disk is the usage of the volume that holds the blobs.
type Disk struct{ Free, Total int64 }

// Disk returns the free and total bytes of the blob volume (zero if the platform cannot tell).
func (b *Blobs) Disk() Disk { return diskUsage(b.dir) }

func (b *Blobs) path(sha string) string { return filepath.Join(b.dir, sha) }
