package session

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestPathMapperMap(t *testing.T) {
	tests := []struct {
		name    string
		sources []string
		target  string
		win     bool
		in      string
		want    string
		ok      bool
	}{
		{"mac → mac", []string{"/Users/a/Develop/W"}, "/Users/b/Dev/W", false, "/Users/a/Develop/W", "/Users/b/Dev/W", true},
		{"mac subdirectory", []string{"/Users/a/Develop/W"}, "/Users/b/Dev/W", false, "/Users/a/Develop/W/src/x.go", "/Users/b/Dev/W/src/x.go", true},
		{"segment boundary", []string{"/Users/a/W"}, "/t", false, "/Users/a/Wanderer", "/Users/a/Wanderer", false},
		{"another project stays", []string{"/Users/a/W"}, "/t", false, "/Users/a/Other/x", "/Users/a/Other/x", false},
		{"mac → windows", []string{"/Users/a/Develop/W"}, `C:\Users\varad\Develop\W`, true, "/Users/a/Develop/W/ios/build", `C:\Users\varad\Develop\W\ios\build`, true},
		{"windows → mac", []string{`C:\Users\varad\Develop\Amber`}, "/Users/b/Develop/Amber", false, `C:\Users\varad\Develop\Amber\source`, "/Users/b/Develop/Amber/source", true},
		{"windows case-insensitive", []string{`C:\Users\varad\Develop\BlockBuster`}, "/x/BB", false, `c:\users\varad\develop\blockbuster\export\html5`, "/x/BB/export/html5", true},
		{"windows space, accent", []string{`C:\Users\Gábor\Saját mappa\p.v2`}, "/Users/g/p.v2", false, `C:\Users\Gábor\Saját mappa\p.v2\a b\c.txt`, "/Users/g/p.v2/a b/c.txt", true},
		{"the longest root wins", []string{"/a", "/a/b"}, "/t", false, "/a/b/c", "/t/c", true},
		{"trailing slash in the root", []string{"/a/b/"}, "/t/", false, "/a/b", "/t", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := NewPathMapper(tt.sources, tt.target, tt.win).Map(tt.in)
			if got != tt.want || ok != tt.ok {
				t.Errorf("Map(%q) = %q,%v; want %q,%v", tt.in, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// Golden: only the known path fields change, every other byte (key order, escaping,
// unknown fields, broken line, line endings) is untouched.
func TestRewriteLinesGolden(t *testing.T) {
	in, err := os.ReadFile("testdata/basic.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	m := NewPathMapper([]string{"/Users/demo/Develop/sample"}, `C:\Users\varad\Develop\sample`, true)
	var out bytes.Buffer
	n, err := RewriteLines(bytes.NewReader(in), &out, m)
	if err != nil {
		t.Fatal(err)
	}
	inLines := strings.SplitAfter(string(in), "\n")
	outLines := strings.SplitAfter(out.String(), "\n")
	if len(inLines) != len(outLines) {
		t.Fatalf("number of lines differs: %d vs %d", len(inLines), len(outLines))
	}
	changedLines := 0
	for i := range inLines {
		a, b := inLines[i], outLines[i]
		if a == b {
			continue
		}
		changedLines++
		// In a rewritten line exactly the new path replaces the old one, nothing else changes.
		r := strings.NewReplacer(
			`"cwd":"/Users/demo/Develop/sample/sub"`, `"cwd":"C:\\Users\\varad\\Develop\\sample\\sub"`,
			`"cwd":"/Users/demo/Develop/sample"`, `"cwd":"C:\\Users\\varad\\Develop\\sample"`,
			`"relocatedCwd":"/Users/demo/Develop/sample"`, `"relocatedCwd":"C:\\Users\\varad\\Develop\\sample"`,
			`"trackedFileBackups":{"/Users/demo/Develop/sample/add.go":`, `"trackedFileBackups":{"C:\\Users\\varad\\Develop\\sample\\add.go":`,
		)
		want := r.Replace(a)
		if b != want {
			t.Errorf("line %d changed unexpectedly:\n in:  %s\n out: %s", i+1, a, b)
		}
		var v any
		if json.Unmarshal([]byte(strings.TrimSpace(b)), &v) != nil {
			t.Errorf("line %d became invalid JSON", i+1)
		}
	}
	// Every line with cwd + file-history-snapshot + relocated is rewritten; the tool_use file_path is NOT.
	if n != changedLines || n != 11 {
		t.Errorf("rewritten lines: n=%d, differing lines=%d, want 11", n, changedLines)
	}
	if !strings.Contains(out.String(), `"file_path":"/Users/demo/Develop/sample/add.go"`) {
		t.Error("the tool_use input must not be rewritten")
	}
	if !strings.Contains(out.String(), "ez nem JSON {\n") || !strings.HasSuffix(out.String(), `"relocatedCwd":"C:\\Users\\varad\\Develop\\sample"}`) {
		t.Error("a bad line or a last line without a terminator got broken")
	}
}

func TestRewriteCRLFAndNoop(t *testing.T) {
	in := "{\"type\":\"user\",\"cwd\":\"/a/b\" , \"x\" : 1}\r\n{\"type\":\"mode\"}\r\n"
	var out bytes.Buffer
	n, err := RewriteLines(strings.NewReader(in), &out, NewPathMapper([]string{"/a/b"}, "/c", false))
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if out.String() != "{\"type\":\"user\",\"cwd\":\"/c\" , \"x\" : 1}\r\n{\"type\":\"mode\"}\r\n" {
		t.Errorf("got %q", out.String())
	}
	// If nothing matches, the output is byte-identical.
	out.Reset()
	n, _ = RewriteLines(strings.NewReader(in), &out, NewPathMapper([]string{"/zzz"}, "/c", false))
	if n != 0 || out.String() != in {
		t.Errorf("noop: n=%d %q", n, out.String())
	}
}
