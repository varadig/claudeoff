package session

import (
	"context"
	"os/exec"
	"regexp"
)

var semverRe = regexp.MustCompile(`\b(\d+\.\d+\.\d+)\b`)

// ParseClaudeVersion a `claude --version` kimenetéből („2.1.329 (Claude Code)”) a verziót adja.
func ParseClaudeVersion(out string) string {
	return semverRe.FindString(out)
}

// LocalClaudeVersion a helyi `claude` verziója; ha nincs PATH-on, "" és hiba.
func LocalClaudeVersion(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "claude", "--version").Output()
	if err != nil {
		return "", err
	}
	return ParseClaudeVersion(string(out)), nil
}
