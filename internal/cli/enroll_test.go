package cli

import (
	"strings"
	"testing"
)

func TestDefaultMachineName(t *testing.T) {
	cases := map[string]string{"MacBook-Pro.local": "MacBook-Pro", "my laptop": "my-laptop", "ünï": "n", "": "machine"}
	for host, want := range cases {
		got := sanitizeMachineName(host)
		if got != want {
			t.Errorf("%q → %q, want %q", host, got, want)
		}
	}
}

func TestReorderKeepsNameValue(t *testing.T) {
	got := strings.Join(reorder([]string{"http://pi:7777", "--name", "box"}), " ")
	if got != "--name box http://pi:7777" {
		t.Errorf("reorder: %q", got)
	}
}
