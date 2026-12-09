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

// ValidSHA256 igaz, ha s kisbetűs hex sha256. Útvonalba csak ilyen kerülhet.
func ValidSHA256(s string) bool { return shaRe.MatchString(s) }

// ErrTooLarge: a feltöltés meghaladta a mérethatárt.
var ErrTooLarge = errors.New("a feltöltés túl nagy")

// ErrChecksum: a feltöltött tartalom sha256-ja eltér a várttól.
var ErrChecksum = errors.New("az sha256 ellenőrzőösszeg nem egyezik")

// Blobs tartalom-címzett fájltár: blobs/<sha256>. A feltöltött bundle-t változatlanul tárolja.
type Blobs struct{ dir string }

// NewBlobs létrehozza a blob könyvtárat.
func NewBlobs(dir string) (*Blobs, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Blobs{dir: dir}, nil
}

// Pending egy ideiglenesen tárolt, még nem véglegesített feltöltés.
type Pending struct {
	b      *Blobs
	tmp    string
	SHA256 string
	Size   int64
}

// Receive streamelve ideiglenes fájlba írja r-t, közben hash-el; maxBytes fölött ErrTooLarge,
// eltérő wantSHA esetén ErrChecksum (és az ideiglenes fájl törlődik).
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

// Open megnyitja az ideiglenes fájlt olvasásra (pl. tartalom-ellenőrzéshez).
func (p *Pending) Open() (*os.File, error) { return os.Open(p.tmp) }

// Commit a végleges helyére (blobs/<sha>) mozgatja; ha már létezik ugyanilyen, azt tartja meg.
func (p *Pending) Commit() error {
	dst := p.b.path(p.SHA256)
	if _, err := os.Stat(dst); err == nil {
		return os.Remove(p.tmp)
	}
	return os.Rename(p.tmp, dst)
}

// Discard eldobja az ideiglenes fájlt.
func (p *Pending) Discard() { os.Remove(p.tmp) }

// Open megnyitja a blobot olvasásra.
func (b *Blobs) Open(sha string) (*os.File, error) {
	if !ValidSHA256(sha) {
		return nil, fmt.Errorf("érvénytelen sha256: %q", sha)
	}
	f, err := os.Open(b.path(sha))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
}

// Exists igaz, ha a blob megvan.
func (b *Blobs) Exists(sha string) bool {
	if !ValidSHA256(sha) {
		return false
	}
	_, err := os.Stat(b.path(sha))
	return err == nil
}

func (b *Blobs) path(sha string) string { return filepath.Join(b.dir, sha) }
