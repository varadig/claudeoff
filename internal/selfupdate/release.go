package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultAPI is the GitHub API root of the project's repository.
const DefaultAPI = "https://api.github.com/repos/varadig/claudeoff"

// Asset is one downloadable file of a release.
type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"` // "sha256:<hex>" when GitHub provides it
}

// Release is a GitHub release.
type Release struct {
	Tag        string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}

// Asset returns the named asset.
func (r Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// AssetName is the release file for a platform, matching the names `make dist` produces.
func AssetName(goos, goarch string) string {
	name := "claudeoff-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// checkURL allows only https, or plain http to the local machine (tests, mirrors on localhost):
// a binary must never be fetched over an interceptable connection.
func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("bad URL %q", raw)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		switch u.Hostname() {
		case "127.0.0.1", "localhost", "::1":
			return nil
		}
	}
	return fmt.Errorf("refusing to download over an insecure connection: %s", raw)
}

func (u *Updater) get(ctx context.Context, rawURL string, limit int64) (*http.Response, error) {
	if err := checkURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "claudeoff-updater")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", req.URL.Host, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, errNotFound
		}
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	if limit > 0 {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(resp.Body, limit), resp.Body}
	}
	return resp, nil
}

var errNotFound = errors.New("not found")

func (u *Updater) client() *http.Client {
	if u.HTTP != nil {
		return u.HTTP
	}
	return &http.Client{Timeout: 10 * time.Minute}
}

func (u *Updater) api() string {
	if u.API != "" {
		return strings.TrimRight(u.API, "/")
	}
	return DefaultAPI
}

func decodeRelease(r io.Reader) (Release, error) {
	var rel Release
	if err := json.NewDecoder(io.LimitReader(r, 4<<20)).Decode(&rel); err != nil {
		return rel, fmt.Errorf("unexpected answer from the release API: %w", err)
	}
	return rel, nil
}

// Latest returns the newest published release; pre-releases only with includePre.
func (u *Updater) Latest(ctx context.Context, includePre bool) (Release, error) {
	if !includePre {
		resp, err := u.get(ctx, u.api()+"/releases/latest", 0)
		if errors.Is(err, errNotFound) {
			return Release{}, errors.New("there is no published release yet")
		}
		if err != nil {
			return Release{}, err
		}
		defer resp.Body.Close()
		return decodeRelease(resp.Body)
	}
	resp, err := u.get(ctx, u.api()+"/releases?per_page=20", 0)
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	var all []Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&all); err != nil {
		return Release{}, fmt.Errorf("unexpected answer from the release API: %w", err)
	}
	for _, r := range all {
		if !r.Draft {
			return r, nil
		}
	}
	return Release{}, errors.New("there is no published release yet")
}

// ByTag returns the release with the given tag.
func (u *Updater) ByTag(ctx context.Context, tag string) (Release, error) {
	resp, err := u.get(ctx, u.api()+"/releases/tags/"+url.PathEscape(tag), 0)
	if errors.Is(err, errNotFound) {
		return Release{}, fmt.Errorf("there is no release %s", tag)
	}
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	return decodeRelease(resp.Body)
}
