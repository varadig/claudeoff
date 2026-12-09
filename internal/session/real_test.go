package session

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRealSessions a gépen lévő valódi sessionökön fut, csak CLAUDEOFF_REAL=1 esetén.
// Tartalmat nem ír ki, csak darabszámokat és azt, hogy a kódolás egyezik-e a mappanévvel.
func TestRealSessions(t *testing.T) {
	if os.Getenv("CLAUDEOFF_REAL") != "1" {
		t.Skip("CLAUDEOFF_REAL=1 kell hozzá")
	}
	home, err := ClaudeHome()
	if err != nil {
		t.Fatal(err)
	}
	dirs, _ := filepath.Glob(filepath.Join(ProjectsDir(home), "*"))
	var sessions, bad, encMatch, encMismatch, noTitle int
	for _, d := range dirs {
		files, err := List(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			s, err := SummarizeFile(f)
			if err != nil {
				t.Fatalf("%s: %v", f.ID, err)
			}
			sessions++
			bad += s.BadLines
			if s.Title == "" {
				noTitle++
			}
			if s.ProjectCwd() != "" {
				// Átmásolt (pl. Windowsról hozott) sessionnél a cwd nem a mappanévhez tartozik.
				if EncodeCwd(s.ProjectCwd()) == filepath.Base(d) {
					encMatch++
				} else {
					encMismatch++
				}
			}
		}
	}
	t.Logf("sessionök: %d, hibás sorok: %d, cím nélkül: %d, kódolás egyezik: %d, eltér (átmásolt?): %d",
		sessions, bad, noTitle, encMatch, encMismatch)
}
