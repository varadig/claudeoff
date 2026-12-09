package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/varadig/claudeoff/internal/session"
)

const sid = "11111111-2222-4333-8444-555555555555"

func TestWriteValidateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	jsonl := filepath.Join(dir, sid+".jsonl")
	aux := filepath.Join(dir, sid)
	hist := filepath.Join(t.TempDir(), sid)
	mustWrite(t, jsonl, "{\"type\":\"user\"}\n")
	mustWrite(t, filepath.Join(aux, "subagents", "agent-1.jsonl"), "{}\n")
	mustWrite(t, filepath.Join(aux, "custom-title.json"), `{"customTitle":"x"}`)
	mustWrite(t, filepath.Join(hist, "abc@v1"), "old")
	if err := os.Symlink("/etc/passwd", filepath.Join(aux, "link")); err != nil {
		t.Logf("symlink nem hozható létre: %v", err)
	}

	f := session.File{ID: sid, JSONL: jsonl, AuxDir: aux}
	var buf bytes.Buffer
	if err := Write(&buf, f, Options{HistoryDir: hist, Patch: map[string][]byte{"changes.diff": []byte("diff")}}); err != nil {
		t.Fatal(err)
	}
	info, err := Validate(bytes.NewReader(buf.Bytes()), sid, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if info.Files != 5 || !info.HasHistory || !info.HasPatch {
		t.Errorf("info = %+v (a symlinknek ki kell maradnia)", info)
	}
	stg := t.TempDir()
	ex, err := Extract(bytes.NewReader(buf.Bytes()), sid, stg, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ex.JSONL); string(b) != "{\"type\":\"user\"}\n" {
		t.Errorf("kibontott jsonl: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(ex.AuxDir, "subagents", "agent-1.jsonl")); string(b) != "{}\n" {
		t.Errorf("aux: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(ex.HistoryDir, "abc@v1")); string(b) != "old" || ex.PatchDir == "" {
		t.Errorf("history/patch: %q %+v", b, ex)
	}
	if _, err := Validate(bytes.NewReader(buf.Bytes()), "22222222-2222-4333-8444-555555555555", 1<<20); err == nil {
		t.Error("más session id-re hibát várunk")
	}
	if _, err := Validate(bytes.NewReader(buf.Bytes()), sid, 10); err == nil || !strings.Contains(err.Error(), "túl nagy") {
		t.Errorf("mérethatár: %v", err)
	}
}

func TestValidateRejectsMalicious(t *testing.T) {
	ok := tar.Header{Name: "session/" + sid + ".jsonl", Typeflag: tar.TypeReg, Mode: 0o600}
	cases := map[string][]tar.Header{
		"zip-slip ..":       {ok, {Name: "session/" + sid + "/../../../etc/x", Typeflag: tar.TypeReg}},
		"abszolút":          {ok, {Name: "/etc/passwd", Typeflag: tar.TypeReg}},
		"backslash":         {ok, {Name: `session\..\x`, Typeflag: tar.TypeReg}},
		"windows meghajtó":  {ok, {Name: "C:/x", Typeflag: tar.TypeReg}},
		"symlink":           {ok, {Name: "session/" + sid + "/l", Typeflag: tar.TypeSymlink, Linkname: "/etc"}},
		"hardlink":          {ok, {Name: "session/" + sid + "/l", Typeflag: tar.TypeLink, Linkname: "session/" + sid + ".jsonl"}},
		"ismeretlen előtag": {ok, {Name: "other/x", Typeflag: tar.TypeReg}},
		"más session":       {{Name: "session/22222222-2222-4333-8444-555555555555.jsonl", Typeflag: tar.TypeReg}},
		"hiányzó jsonl":     {{Name: "patch/x", Typeflag: tar.TypeReg}},
		"ismétlődő":         {ok, ok},
		"pont szegmens":     {ok, {Name: "session/" + sid + "/./x", Typeflag: tar.TypeReg}},
		"gyökér fájlként":   {ok, {Name: "session", Typeflag: tar.TypeReg}},
		"aux fájlként":      {ok, {Name: "session/" + sid, Typeflag: tar.TypeReg}},
	}
	for name, hdrs := range cases {
		t.Run(name, func(t *testing.T) {
			data := makeTar(t, hdrs)
			if _, err := Validate(bytes.NewReader(data), sid, 1<<20); err == nil {
				t.Error("Validate: hibát várunk")
			}
			// Extract itself also protects (not only Validate) and writes nothing outside the staging dir.
			parent := t.TempDir()
			stg := filepath.Join(parent, "stg")
			os.Mkdir(stg, 0o700)
			if _, err := Extract(bytes.NewReader(data), sid, stg, 1<<20); err == nil && name != "ismétlődő" && name != "gyökér fájlként" && name != "aux fájlként" {
				t.Error("Extract: hibát várunk")
			}
			entries, _ := os.ReadDir(parent)
			if len(entries) != 1 {
				t.Errorf("a staging mappán kívül fájl keletkezett: %v", entries)
			}
		})
	}
	if _, err := Validate(strings.NewReader("nem gzip"), sid, 1<<20); err == nil {
		t.Error("nem gzip bemenetre hibát várunk")
	}
}

func TestValidateAcceptsRootDirs(t *testing.T) {
	hdrs := []tar.Header{
		{Name: "./", Typeflag: tar.TypeDir},
		{Name: "session/", Typeflag: tar.TypeDir},
		{Name: "session/" + sid + ".jsonl", Typeflag: tar.TypeReg},
		{Name: "history/", Typeflag: tar.TypeDir},
	}
	if _, err := Validate(bytes.NewReader(makeTar(t, hdrs[1:])), sid, 1<<20); err != nil {
		t.Errorf("szabványos tar gyökérkönyvtárakkal: %v", err)
	}
	if _, err := Validate(bytes.NewReader(makeTar(t, hdrs)), sid, 1<<20); err == nil {
		t.Error("a ./ bejegyzést továbbra is elutasítjuk")
	}
}

func makeTar(t *testing.T, hdrs []tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range hdrs {
		h := h
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func mustWrite(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}
