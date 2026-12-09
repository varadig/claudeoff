package session

import (
	"strconv"
	"strings"
	"testing"
)

func asst(in, cacheRead, cacheCreate int, sidechain bool) string {
	return `{"type":"assistant","isSidechain":` + strconv.FormatBool(sidechain) + `,"message":{"role":"assistant","content":[{"type":"text","text":"ok"}],` +
		`"usage":{"input_tokens":` + strconv.Itoa(in) + `,"cache_read_input_tokens":` + strconv.Itoa(cacheRead) +
		`,"cache_creation_input_tokens":` + strconv.Itoa(cacheCreate) + `,"output_tokens":5}}}` + "\n"
}

const boundary = `{"type":"system","subtype":"compact_boundary","isSidechain":false,"compactMetadata":{"trigger":"manual","preTokens":180000}}` + "\n"

func TestContextTokens(t *testing.T) {
	sum := func(in string) Summary {
		t.Helper()
		s, err := Summarize(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// The last main-chain reply counts: input + cache read + cache creation.
	s := sum(asst(10, 90000, 1000, false) + asst(5, 120000, 2000, false))
	if s.ContextTokens != 122005 || s.JustCompacted {
		t.Errorf("got %d compacted=%v, want 122005 false", s.ContextTokens, s.JustCompacted)
	}
	// A sidechain (subagent) reply does not describe the main context.
	s = sum(asst(5, 120000, 0, false) + asst(1, 900000, 0, true))
	if s.ContextTokens != 120005 {
		t.Errorf("sidechain counted: %d", s.ContextTokens)
	}
	// Compaction resets the figure until the next reply, which shows the small new context.
	s = sum(asst(5, 170000, 0, false) + boundary)
	if s.ContextTokens != 0 || !s.JustCompacted {
		t.Errorf("after compaction: %d compacted=%v", s.ContextTokens, s.JustCompacted)
	}
	s = sum(asst(5, 170000, 0, false) + boundary + asst(3, 60000, 2000, false))
	if s.ContextTokens != 62003 || s.JustCompacted {
		t.Errorf("reply after compaction: %d compacted=%v", s.ContextTokens, s.JustCompacted)
	}
	// No usage at all (older or unknown format): unknown, not an error.
	s = sum(`{"type":"assistant","message":{"role":"assistant","content":"hi"}}` + "\n")
	if s.ContextTokens != 0 || s.JustCompacted {
		t.Errorf("no usage: %d", s.ContextTokens)
	}
}
