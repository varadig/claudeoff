package protocol

import "fmt"

// ContextLargeTokens is the context size above which resuming gets noticeably expensive and a
// /compact before handing off is worth suggesting.
const ContextLargeTokens = 150_000

// FormatTokens renders a token count compactly: 950, 182k, 1.2M.
func FormatTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%dk", (n+500)/1_000)
	}
	return fmt.Sprint(n)
}
