package web

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Only files with such names can be downloaded, so path manipulation is impossible.
var downloadRe = regexp.MustCompile(`^(?:claudeoff-(darwin|linux|windows)-(amd64|arm64)(?:\.exe)?|setup-windows\.ps1)$`)

// Download is a downloadable CLI binary.
type Download struct {
	Name, OS, Arch string
	Size           int64
}

func (d *Dashboard) listDownloads() []Download {
	if d.downloads == "" {
		return nil
	}
	entries, err := os.ReadDir(d.downloads)
	if err != nil {
		return nil
	}
	var out []Download
	for _, e := range entries {
		m := downloadRe.FindStringSubmatch(e.Name())
		if m == nil || m[1] == "" || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Download{Name: e.Name(), OS: m[1], Arch: m[2], Size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (d *Dashboard) download(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if d.downloads == "" || !downloadRe.MatchString(name) {
		d.fail(w, r, http.StatusNotFound, "Nincs ilyen letöltés.")
		return
	}
	f, err := os.Open(filepath.Join(d.downloads, name))
	if err != nil {
		d.fail(w, r, http.StatusNotFound, "Nincs ilyen letöltés.")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		d.fail(w, r, http.StatusNotFound, "Nincs ilyen letöltés.")
		return
	}
	if strings.HasSuffix(name, ".ps1") {
		// For `irm | iex` / scriptblock execution it must arrive as text, marked as UTF-8.
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	http.ServeContent(w, r, name, st.ModTime(), f)
}
