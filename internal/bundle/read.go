package bundle

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
)

// OpenJSONL streams the bundle's session/<id>.jsonl content to fn (without unpacking).
func OpenJSONL(r io.Reader, sessionID string, fn func(io.Reader) error) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	want := sessionPrefix + sessionID + ".jsonl"
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("the bundle does not contain %s", want)
		}
		if err != nil {
			return err
		}
		if hdr.Name == want && hdr.Typeflag == tar.TypeReg {
			return fn(tr)
		}
	}
}
