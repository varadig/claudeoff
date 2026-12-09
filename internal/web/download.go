package web

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// Csak ilyen nevű fájl tölthető le, így útvonal-manipuláció nem lehetséges.
var downloadRe = regexp.MustCompile(`^claudeoff-(darwin|linux|windows)-(amd64|arm64)(\.exe)?$`)

// Download egy letölthető CLI bináris.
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
		if m == nil || !e.Type().IsRegular() {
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
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(w, r, name, st.ModTime(), f)
}
