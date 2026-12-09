package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestContextLine(t *testing.T) {
	line := func(tokens int, compacted, push bool) string {
		var out bytes.Buffer
		(&UI{Out: &out, Err: &out}).contextLine(tokens, compacted, push)
		return out.String()
	}
	if got := line(0, false, true); got != "" {
		t.Errorf("unknown context must print nothing, got %q", got)
	}
	if got := line(62_000, false, true); !strings.Contains(got, "~62k tokens") || strings.Contains(got, "tip") {
		t.Errorf("small context: %q", got)
	}
	got := line(182_000, false, true)
	if !strings.Contains(got, "~182k tokens (large)") || !strings.Contains(got, "/compact") || !strings.Contains(got, "push again") {
		t.Errorf("large context on push: %q", got)
	}
	if got := line(182_000, false, false); !strings.Contains(got, "/compact after resuming") || strings.Contains(got, "push again") {
		t.Errorf("large context on pull: %q", got)
	}
	if got := line(0, true, true); !strings.Contains(got, "just compacted") {
		t.Errorf("just compacted: %q", got)
	}
}
