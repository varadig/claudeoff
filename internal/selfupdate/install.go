package selfupdate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// maxBinary bounds a download; the real binaries are ~7 MB.
const maxBinary = 200 << 20

// Updater replaces Exe with a release binary.
type Updater struct {
	API    string       // GitHub API root; DefaultAPI if empty
	HTTP   *http.Client // optional
	Exe    string       // the binary to replace (symlinks already resolved)
	GOOS   string       // default runtime.GOOS
	GOARCH string       // default runtime.GOARCH
	// Verify checks the downloaded binary before it replaces the current one;
	// the default runs it with `version` and expects the release tag in the output.
	Verify func(path, tag string) error
}

// Install downloads the release's binary for this platform, checks its sha256 against the release's
// SHA256SUMS (and GitHub's own digest when present), runs it once, and swaps it in. The previous binary is
// kept as <Exe>.old. Any failure leaves the current binary untouched.
func (u *Updater) Install(ctx context.Context, rel Release, progress func(string)) error {
	if progress == nil {
		progress = func(string) {}
	}
	goos, goarch := u.GOOS, u.GOARCH
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	name := AssetName(goos, goarch)
	asset, ok := rel.Asset(name)
	if !ok {
		return fmt.Errorf("release %s has no binary for %s/%s (%s)", rel.Tag, goos, goarch, name)
	}
	sums, ok := rel.Asset("SHA256SUMS")
	if !ok {
		return fmt.Errorf("release %s has no SHA256SUMS; refusing to install an unverifiable binary", rel.Tag)
	}

	old := u.Exe + ".old"
	_ = os.Remove(old) // a leftover from the previous update (on Windows it could not be deleted while running)

	dir := filepath.Dir(u.Exe)
	tmp, err := os.CreateTemp(dir, ".claudeoff-update-*"+filepath.Ext(u.Exe))
	if err != nil {
		return fmt.Errorf("cannot write to %s (%v): reinstall from a shell that may write there, e.g. with sudo", dir, err)
	}
	tmpPath := tmp.Name()
	defer func() { tmp.Close(); os.Remove(tmpPath) }() // no-op after a successful rename

	want, err := u.expectedSum(ctx, sums, name)
	if err != nil {
		return err
	}
	if d := strings.TrimPrefix(strings.ToLower(asset.Digest), "sha256:"); asset.Digest != "" && d != want {
		return fmt.Errorf("the checksums of %s disagree (SHA256SUMS %s, GitHub %s): not installing", name, want[:12], d[:min(12, len(d))])
	}

	progress(fmt.Sprintf("Downloading %s %s (%.1f MB)…", rel.Tag, name, float64(asset.Size)/(1<<20)))
	resp, err := u.get(ctx, asset.URL, maxBinary)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		return fmt.Errorf("download interrupted: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("the download is corrupt or was tampered with: sha256 %s, expected %s", got[:12], want[:12])
	}
	progress("sha256 verified")
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return err
	}
	verify := u.Verify
	if verify == nil {
		verify = runVersion
	}
	if err := verify(tmpPath, rel.Tag); err != nil {
		return fmt.Errorf("the downloaded binary does not run correctly, not installing: %w", err)
	}

	// Move the running binary aside first: this is allowed on every platform (Windows refuses to overwrite
	// or delete a running .exe but does rename it), then put the new one in its place.
	if err := os.Rename(u.Exe, old); err != nil {
		return fmt.Errorf("cannot replace %s: %w", u.Exe, err)
	}
	if err := os.Rename(tmpPath, u.Exe); err != nil {
		if rerr := os.Rename(old, u.Exe); rerr != nil {
			return fmt.Errorf("installing failed (%v) and restoring failed too: your previous binary is at %s", err, old)
		}
		return fmt.Errorf("cannot install the new binary: %w", err)
	}
	// The short alias (cloff) is a hard link or a copy of the binary that was just moved aside: bring it along.
	switch refreshed, err := refreshAlias(u.Exe, old); {
	case err != nil:
		progress(fmt.Sprintf("warning: could not refresh the %s alias: %v (run `claudeoff alias install`)", AliasName, err))
	case refreshed:
		progress("refreshed the " + AliasName + " alias")
	}
	return nil
}

// expectedSum reads the release's SHA256SUMS (sha256sum format) and returns the sum of file name.
func (u *Updater) expectedSum(ctx context.Context, sums Asset, name string) (string, error) {
	resp, err := u.get(ctx, sums.URL, 1<<20)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name && len(fields[0]) == 64 {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("SHA256SUMS has no entry for %s", name)
}

func runVersion(path, tag string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("`version` failed: %w", err)
	}
	if !strings.Contains(out.String(), tag) {
		return fmt.Errorf("it reports %q, expected %s", strings.TrimSpace(out.String()), tag)
	}
	return nil
}
