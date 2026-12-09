package protocol

import "testing"

func TestFormatTokens(t *testing.T) {
	for in, want := range map[int]string{0: "0", 950: "950", 1_000: "1k", 62_650: "63k", 182_400: "182k", 999_600: "1000k", 1_250_000: "1.2M"} {
		if got := FormatTokens(in); got != want {
			t.Errorf("FormatTokens(%d) = %q, want %q", in, got, want)
		}
	}
}
