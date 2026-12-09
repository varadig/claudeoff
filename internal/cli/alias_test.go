package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPrimaryOf(t *testing.T) {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	dir := t.TempDir()
	main := filepath.Join(dir, "claudeoff"+ext)
	alias := filepath.Join(dir, "cloff"+ext)
	if got := primaryOf(alias); got != alias {
		t.Fatalf("without sibling: %q", got)
	}
	if err := os.WriteFile(main, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := primaryOf(alias); got != main {
		t.Fatalf("alias -> %q, want %q", got, main)
	}
	if got := primaryOf(main); got != main {
		t.Fatalf("main -> %q", got)
	}
}
