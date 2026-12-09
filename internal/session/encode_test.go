package session

import (
	"strings"
	"testing"
)

func TestEncodeCwd(t *testing.T) {
	long := "/private/tmp/claude-502/-Users-varadig-Develop-ClaudeHandoff/f36ae043-d7d6-4b94-a5dc-d8c08ee522e3/scratchpad/encprobe/" +
		strings.Repeat("hosszu", 40)
	tests := []struct {
		name, in, want string
	}{
		{"macOS projekt", "/Users/x/Develop/Wanderer", "-Users-x-Develop-Wanderer"},
		{"macOS space", "/Users/x/Library/Application Support/Claude", "-Users-x-Library-Application-Support-Claude"},
		{"linux", "/home/x/src/my_proj", "-home-x-src-my-proj"},
		{"existing hyphen", "/tmp/claude-502/-Users", "-tmp-claude-502--Users"},
		{"accent, underscore, dot", "/x/Ékezet_próba.v1", "-x--kezet-pr-ba-v1"},
		{"punctuation", "/x/a b+c@d(e)~f", "-x-a-b-c-d-e--f"},
		{"emoji = two UTF-16 units", "/x/a😀b", "-x-a--b"},
		{"windows", `C:\Users\varad\Develop\Amber`, "C--Users-varad-Develop-Amber"},
		{"windows space, accent, dot", `C:\Users\Gábor\Saját mappa\proj.v2`, "C--Users-G-bor-Saj-t-mappa-proj-v2"},
		{"windows lowercase drive", `d:\work\x`, "d--work-x"},
		{"UNC", `\\nas\share\proj`, "--nas-share-proj"},
		// Real Claude Code output (2.1.329).
		{"long: truncation + hash", long,
			"-private-tmp-claude-502--Users-varadig-Develop-ClaudeHandoff-f36ae043-d7d6-4b94-a5dc-d8c08ee522e3-scratchpad-encprobe-hosszuhosszuhosszuhosszuhosszuhosszuhosszuhosszuhosszuhosszuhosszuhosszuhosszuhoss-wlbgd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EncodeCwd(tt.in); got != tt.want {
				t.Errorf("EncodeCwd(%q)\n got  %q\n want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestEncodeCwdLengthBoundary(t *testing.T) {
	exact := "/" + strings.Repeat("a", maxEncodedLen-1)
	if got := EncodeCwd(exact); got != "-"+strings.Repeat("a", maxEncodedLen-1) {
		t.Errorf("must not truncate at 200 characters yet, got len %d", len(got))
	}
	got := EncodeCwd(exact + "b")
	if !strings.HasPrefix(got, "-"+strings.Repeat("a", maxEncodedLen-1)+"-") {
		t.Errorf("truncation + hash expected at 201 characters, got %q", got)
	}
}
