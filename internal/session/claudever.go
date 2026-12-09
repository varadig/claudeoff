package session

import (
	"context"
	"os/exec"
	"regexp"
)

var semverRe = regexp.MustCompile(`\b(\d+\.\d+\.\d+)\b`)

// ParseClaudeVersion extracts the version from `claude --version` output ("2.1.329 (Claude Code)").
func ParseClaudeVersion(out string) string {
	return semverRe.FindString(out)
}

// LocalClaudeVersion is the local `claude` version; "" and an error if it is not on PATH.
func LocalClaudeVersion(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "claude", "--version").Output()
	if err != nil {
		return "", err
	}
	return ParseClaudeVersion(string(out)), nil
}
