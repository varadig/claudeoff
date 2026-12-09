package cli

import "github.com/varadig/claudeoff/internal/protocol"

// contextLine prints the size of the model context the session carries, with a tip when it is large.
// tokens == 0 means unknown (nothing to print unless the session was just compacted).
func (u *UI) contextLine(tokens int, justCompacted bool, forPush bool) {
	switch {
	case justCompacted && tokens == 0:
		u.Printf("  context: %s\n", u.c(cGreen, "just compacted — the next reply starts from a small context"))
	case tokens == 0:
	case tokens < protocol.ContextLargeTokens:
		u.Printf("  context: ~%s tokens\n", protocol.FormatTokens(tokens))
	default:
		u.Printf("  context: %s\n", u.c(cYellow, "~"+protocol.FormatTokens(tokens)+" tokens (large)"))
		if forPush {
			u.Printf("  %s Resuming on another machine re-reads all of it uncached on the first reply. If you do not\n"+
				"     need the full history, run /compact in Claude Code and push again (it costs one summarization call,\n"+
				"     usually cheap on this machine while the cache is warm).\n", u.c(cDim, "tip:"))
		} else {
			u.Printf("  %s the first reply here re-reads all of it uncached. /compact after resuming makes later turns cheaper.\n", u.c(cDim, "tip:"))
		}
	}
}
