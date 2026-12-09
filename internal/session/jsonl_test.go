package session

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// Golden test: line-by-line reading returns the original byte-exactly,
// including the broken line, CRLF and the last line without a terminator.
func TestForEachLineRoundTrip(t *testing.T) {
	huge := strings.Repeat("x", 300*1024) // larger than the 64 KiB buffer
	inputs := map[string][]byte{
		"empty":         nil,
		"egy sor":       []byte("{}\n"),
		"no terminator": []byte("{}\n{\"a\":1}"),
		"crlf":          []byte("{}\r\n{}\r\n"),
		"empty lines":   []byte("\n\n{}\n\n"),
		"long line":     []byte(`{"t":"` + huge + "\"}\n{}\n"),
		"long last":     []byte(`{"t":"` + huge + `"}`),
	}
	if b, err := os.ReadFile("testdata/basic.jsonl"); err == nil {
		inputs["fixture"] = b
	} else {
		t.Fatal(err)
	}
	for name, in := range inputs {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			n := 0
			err := ForEachLine(bytes.NewReader(in), func(raw []byte) error {
				n++
				out.Write(raw)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), in) {
				t.Fatalf("differs: %d bytes instead of %d", len(in), out.Len())
			}
			if want := bytes.Count(in, []byte("\n")) + boolInt(len(in) > 0 && in[len(in)-1] != '\n'); n != want {
				t.Errorf("number of lines %d, want %d", n, want)
			}
		})
	}
}

func TestTrimEOL(t *testing.T) {
	for in, want := range map[string]string{"a\n": "a", "a\r\n": "a", "a": "a", "\n": "", "a\r": "a\r"} {
		if got := string(TrimEOL([]byte(in))); got != want {
			t.Errorf("TrimEOL(%q) = %q, want %q", in, got, want)
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
