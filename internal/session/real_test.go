package session

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRealSessions runs on the real sessions on this machine, only with CLAUDEOFF_REAL=1.
// It prints no content, only counts and whether the encoding matches the directory name.
func TestRealSessions(t *testing.T) {
	if os.Getenv("CLAUDEOFF_REAL") != "1" {
		t.Skip("requires CLAUDEOFF_REAL=1")
	}
	home, err := ClaudeHome()
	if err != nil {
		t.Fatal(err)
	}
	dirs, _ := filepath.Glob(filepath.Join(ProjectsDir(home), "*"))
	var sessions, bad, encMatch, encMismatch, noTitle, noContext, largeContext, maxContext int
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
			switch {
			case s.ContextTokens == 0:
				noContext++
			case s.ContextTokens >= 150_000:
				largeContext++
			}
			maxContext = max(maxContext, s.ContextTokens)
			if s.ProjectCwd() != "" {
				// For a copied session (e.g. brought from Windows) the cwd does not belong to the directory name.
				if EncodeCwd(s.ProjectCwd()) == filepath.Base(d) {
					encMatch++
				} else {
					encMismatch++
				}
			}
		}
	}
	t.Logf("context: unknown %d, large (>=150k) %d, max %d", noContext, largeContext, maxContext)
	t.Logf("sessions: %d, bad lines: %d, untitled: %d, encoding matches: %d, differs (copied?): %d",
		sessions, bad, noTitle, encMatch, encMismatch)
}
