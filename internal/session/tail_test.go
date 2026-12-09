package session

import (
	"os"
	"testing"
)

func TestTail(t *testing.T) {
	f, err := os.Open("testdata/basic.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ms, err := Tail(f, 10)
	if err != nil {
		t.Fatal(err)
	}
	// user prompt, assistant (Write tool + szöveg összevonva), user prompt
	if len(ms) != 3 {
		t.Fatalf("üzenetek: %d %+v", len(ms), ms)
	}
	if ms[0].Role != "user" || ms[1].Role != "assistant" || ms[2].Role != "user" {
		t.Errorf("szerepek: %+v", ms)
	}
	if len(ms[1].ToolNames) != 1 || ms[1].ToolNames[0] != "Write" || ms[1].Text != "Kész: az <b>add.go</b> létrejött." {
		t.Errorf("asszisztens: %+v", ms[1])
	}
	f.Seek(0, 0)
	if ms, _ := Tail(f, 1); len(ms) != 1 || ms[0].Role != "user" {
		t.Errorf("n=1: %+v", ms)
	}
}
