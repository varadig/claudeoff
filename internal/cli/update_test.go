package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/varadig/claudeoff/internal/version"
)

// The install path itself is covered in internal/selfupdate; here only the decisions that must not
// touch the binary (the test binary would otherwise replace itself).
func TestUpdateDecisions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"tag_name":"v0.2.0","assets":[]}`))
	}))
	defer srv.Close()
	t.Setenv(EnvUpdateAPI, srv.URL)
	t.Setenv("NO_COLOR", "1")
	old := version.Version
	t.Cleanup(func() { version.Version = old })

	cases := []struct {
		version string
		args    []string
		code    int
		want    string
	}{
		{"v0.1.0", []string{"--check"}, 0, "An update is available"},
		{"v0.2.0", []string{"--check"}, 0, "up to date"},
		{"v0.2.0", nil, 0, "Already up to date"},
		{"v0.3.0-1-gabc1234", nil, 0, "newer than the latest release"},
		{"v0.3.0-1-gabc1234", []string{"--check"}, 0, "newer than the release"},
		{"dev", nil, 1, "development build"},
		{"dev", []string{"--check"}, 0, "development build"},
	}
	for _, c := range cases {
		version.Version = c.version
		code, out := run(t, append([]string{"update"}, c.args...)...)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("version %q args %v: exit %d, output %q; want exit %d containing %q", c.version, c.args, code, out, c.code, c.want)
		}
	}
	// A server error is reported, not swallowed.
	t.Setenv(EnvUpdateAPI, "http://127.0.0.1:1")
	if code, out := run(t, "update", "--check"); code == 0 || !strings.Contains(out, "cannot reach") {
		t.Errorf("unreachable API: %d %q", code, out)
	}
}
