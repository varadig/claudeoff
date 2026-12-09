package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseAndRelate(t *testing.T) {
	ok := map[string]Version{
		"v1.2.3":                  {1, 2, 3, "", 0},
		"1.2.3":                   {1, 2, 3, "", 0},
		"v0.1.0-rc1":              {0, 1, 0, "rc1", 0},
		"v0.1.0-2-gc527f74":       {0, 1, 0, "", 2},
		"v0.1.0-2-gc527f74-dirty": {0, 1, 0, "", 2},
		"v0.2.0-rc1-3-gabcdef1":   {0, 2, 0, "rc1", 3},
	}
	for in, want := range ok {
		if got, good := ParseVersion(in); !good || got != want {
			t.Errorf("ParseVersion(%q) = %+v,%v; want %+v", in, got, good, want)
		}
	}
	for _, bad := range []string{"", "dev", "6eff452-dirty", "v1.2", "latest"} {
		if _, good := ParseVersion(bad); good {
			t.Errorf("ParseVersion(%q) should fail", bad)
		}
	}
	for _, c := range []struct {
		cur, tag string
		want     State
	}{
		{"v0.1.0", "v0.2.0", UpdateAvailable},
		{"v0.1.0", "v0.1.1", UpdateAvailable},
		{"v0.1.0", "v1.0.0", UpdateAvailable},
		{"v0.1.0", "v0.1.0", UpToDate},
		{"v0.2.0", "v0.1.9", Newer},
		{"v0.1.0-2-gc527f74", "v0.1.0", Newer}, // a dev build past the tag
		{"v0.1.0-2-gc527f74", "v0.2.0", UpdateAvailable},
		{"v0.2.0-rc1", "v0.2.0", UpdateAvailable}, // a pre-release is older than its final
		{"v0.2.0", "v0.2.0-rc1", Newer},
		{"dev", "v0.2.0", Unknown},
		{"v0.1.0", "nonsense", Unknown},
	} {
		if got := Relate(c.cur, c.tag); got != c.want {
			t.Errorf("Relate(%q,%q) = %v, want %v", c.cur, c.tag, got, c.want)
		}
	}
}

func TestAssetName(t *testing.T) {
	for _, c := range [][3]string{{"windows", "amd64", "claudeoff-windows-amd64.exe"}, {"darwin", "arm64", "claudeoff-darwin-arm64"}, {"linux", "amd64", "claudeoff-linux-amd64"}} {
		if got := AssetName(c[0], c[1]); got != c[2] {
			t.Errorf("AssetName(%s,%s) = %s", c[0], c[1], got)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://github.com/x": true, "http://127.0.0.1:8080/x": true, "http://localhost/x": true,
		"http://github.com/x": false, "http://evil.example/x": false, "ftp://x/y": false, "file:///etc/passwd": false,
	} {
		if (checkURL(url) == nil) != ok {
			t.Errorf("checkURL(%q) ok=%v, want %v", url, !ok, ok)
		}
	}
}

// fakeRelease serves a release with a binary for the current platform; hooks let tests corrupt parts of it.
type fakeRelease struct {
	srv       *httptest.Server
	tag       string
	binary    []byte
	sums      string // overrides SHA256SUMS content when not empty
	digest    string // overrides the asset digest when not empty
	noSums    bool
	noBinary  bool
	pre       bool
	served    []byte // what the download URL really returns, if different from binary
	downloads int
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func newFake(t *testing.T, tag, content string) *fakeRelease {
	t.Helper()
	f := &fakeRelease{tag: tag, binary: []byte(content)}
	name := AssetName(runtime.GOOS, runtime.GOARCH)
	mux := http.NewServeMux()
	release := func() Release {
		rel := Release{Tag: f.tag, Prerelease: f.pre}
		if !f.noBinary {
			a := Asset{Name: name, URL: f.srv.URL + "/dl/" + name, Size: int64(len(f.binary)), Digest: "sha256:" + sha(f.binary)}
			if f.digest != "" {
				a.Digest = f.digest
			}
			rel.Assets = append(rel.Assets, a)
		}
		if !f.noSums {
			rel.Assets = append(rel.Assets, Asset{Name: "SHA256SUMS", URL: f.srv.URL + "/dl/SHA256SUMS"})
		}
		return rel
	}
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(release()) })
	mux.HandleFunc("/releases/tags/", func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.URL.Path, "/releases/tags/") != f.tag {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(release())
	})
	mux.HandleFunc("/releases", func(w http.ResponseWriter, r *http.Request) {
		draft := release()
		draft.Draft, draft.Tag = true, "v9.9.9"
		json.NewEncoder(w).Encode([]Release{draft, release()})
	})
	mux.HandleFunc("/dl/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) {
		if f.sums != "" {
			fmt.Fprint(w, f.sums)
			return
		}
		fmt.Fprintf(w, "%s  %s\n%s  other-file\n", sha(f.binary), name, strings.Repeat("0", 64))
	})
	mux.HandleFunc("/dl/"+name, func(w http.ResponseWriter, r *http.Request) {
		f.downloads++
		if f.served != nil {
			w.Write(f.served)
			return
		}
		w.Write(f.binary)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func newUpdater(t *testing.T, f *fakeRelease, current string) (*Updater, string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "claudeoff"+map[bool]string{true: ".exe", false: ""}[runtime.GOOS == "windows"])
	if err := os.WriteFile(exe, []byte(current), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Updater{API: f.srv.URL, Exe: exe, Verify: func(string, string) error { return nil }}, exe
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLatestAndByTag(t *testing.T) {
	f := newFake(t, "v0.2.0", "new")
	u, _ := newUpdater(t, f, "old")
	ctx := context.Background()
	rel, err := u.Latest(ctx, false)
	if err != nil || rel.Tag != "v0.2.0" || len(rel.Assets) != 2 {
		t.Fatalf("Latest: %+v %v", rel, err)
	}
	// With pre-releases included the draft is skipped.
	if rel, err := u.Latest(ctx, true); err != nil || rel.Tag != "v0.2.0" {
		t.Errorf("Latest(pre): %+v %v", rel, err)
	}
	if rel, err := u.ByTag(ctx, "v0.2.0"); err != nil || rel.Tag != "v0.2.0" {
		t.Errorf("ByTag: %+v %v", rel, err)
	}
	if _, err := u.ByTag(ctx, "v7.7.7"); err == nil || !strings.Contains(err.Error(), "no release v7.7.7") {
		t.Errorf("unknown tag: %v", err)
	}
	// An API without releases gives a readable error.
	empty := httptest.NewServer(http.NotFoundHandler())
	defer empty.Close()
	if _, err := (&Updater{API: empty.URL}).Latest(ctx, false); err == nil || !strings.Contains(err.Error(), "no published release") {
		t.Errorf("no releases: %v", err)
	}
	if _, err := (&Updater{API: "http://example.invalid/x"}).Latest(ctx, false); err == nil || !strings.Contains(err.Error(), "insecure") {
		t.Errorf("insecure API: %v", err)
	}
}

func TestInstallSwapsBinary(t *testing.T) {
	f := newFake(t, "v0.2.0", "NEW-BINARY")
	u, exe := newUpdater(t, f, "OLD-BINARY")
	rel, _ := u.Latest(context.Background(), false)
	var msgs []string
	if err := u.Install(context.Background(), rel, func(s string) { msgs = append(msgs, s) }); err != nil {
		t.Fatal(err)
	}
	if read(t, exe) != "NEW-BINARY" || read(t, exe+".old") != "OLD-BINARY" {
		t.Errorf("exe=%q old=%q", read(t, exe), read(t, exe+".old"))
	}
	if len(msgs) < 2 || !strings.Contains(strings.Join(msgs, "|"), "verified") {
		t.Errorf("progress: %v", msgs)
	}
	// No temp files are left next to the binary.
	entries, _ := os.ReadDir(filepath.Dir(exe))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".claudeoff-update-") {
			t.Errorf("leftover %s", e.Name())
		}
	}
	// A second update removes the previous .old first and keeps a fresh one.
	f.binary = []byte("NEWER")
	rel, _ = u.Latest(context.Background(), false)
	if err := u.Install(context.Background(), rel, nil); err != nil {
		t.Fatal(err)
	}
	if read(t, exe) != "NEWER" || read(t, exe+".old") != "NEW-BINARY" {
		t.Errorf("second update: exe=%q old=%q", read(t, exe), read(t, exe+".old"))
	}
}

func TestInstallRefusesBadInput(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*fakeRelease)
		want  string
	}{
		{"download differs from the published checksum", func(f *fakeRelease) { f.served = []byte("TAMPERED") }, "corrupt or was tampered"},
		{"digest disagrees with SHA256SUMS", func(f *fakeRelease) { f.digest = "sha256:" + strings.Repeat("b", 64) }, "disagree"},
		{"no SHA256SUMS", func(f *fakeRelease) { f.noSums = true }, "unverifiable"},
		{"no binary for this platform", func(f *fakeRelease) { f.noBinary = true }, "no binary for"},
		{"no entry in SHA256SUMS", func(f *fakeRelease) { f.sums = strings.Repeat("c", 64) + "  something-else\n" }, "no entry"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "v0.2.0", "NEW")
			c.setup(f)
			u, exe := newUpdater(t, f, "OLD")
			rel, _ := u.Latest(context.Background(), false)
			err := u.Install(context.Background(), rel, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %v, want it to contain %q", err, c.want)
			}
			if read(t, exe) != "OLD" {
				t.Error("the current binary must stay untouched")
			}
			if _, err := os.Stat(exe + ".old"); err == nil {
				t.Error("no .old may be created on failure")
			}
			entries, _ := os.ReadDir(filepath.Dir(exe))
			if len(entries) != 1 {
				t.Errorf("temp files left behind: %v", entries)
			}
		})
	}
}

func TestInstallVerifyFailureKeepsOld(t *testing.T) {
	f := newFake(t, "v0.2.0", "NEW")
	u, exe := newUpdater(t, f, "OLD")
	u.Verify = func(string, string) error { return fmt.Errorf("boom") }
	rel, _ := u.Latest(context.Background(), false)
	if err := u.Install(context.Background(), rel, nil); err == nil || !strings.Contains(err.Error(), "does not run correctly") {
		t.Fatalf("got %v", err)
	}
	if read(t, exe) != "OLD" {
		t.Error("current binary changed")
	}
}

func TestInstallUnwritableDir(t *testing.T) {
	f := newFake(t, "v0.2.0", "NEW")
	u := &Updater{API: f.srv.URL, Exe: filepath.Join(t.TempDir(), "no-such-dir", "claudeoff"), Verify: func(string, string) error { return nil }}
	rel, _ := u.Latest(context.Background(), false)
	if err := u.Install(context.Background(), rel, nil); err == nil || !strings.Contains(err.Error(), "cannot write to") {
		t.Errorf("got %v", err)
	}
}

func TestRunVersionChecksTag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	good := filepath.Join(t.TempDir(), "good")
	os.WriteFile(good, []byte("#!/bin/sh\necho claudeoff v0.2.0\n"), 0o755)
	if err := runVersion(good, "v0.2.0"); err != nil {
		t.Errorf("good: %v", err)
	}
	if err := runVersion(good, "v0.3.0"); err == nil {
		t.Error("a wrong version string must be rejected")
	}
	bad := filepath.Join(t.TempDir(), "bad")
	os.WriteFile(bad, []byte("#!/bin/sh\nexit 3\n"), 0o755)
	if err := runVersion(bad, "v0.2.0"); err == nil {
		t.Error("a failing binary must be rejected")
	}
}
