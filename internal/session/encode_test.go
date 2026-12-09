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
		{"macOS szóköz", "/Users/x/Library/Application Support/Claude", "-Users-x-Library-Application-Support-Claude"},
		{"linux", "/home/x/src/my_proj", "-home-x-src-my-proj"},
		{"meglévő kötőjel", "/tmp/claude-502/-Users", "-tmp-claude-502--Users"},
		{"ékezet, aláhúzás, pont", "/x/Ékezet_próba.v1", "-x--kezet-pr-ba-v1"},
		{"írásjelek", "/x/a b+c@d(e)~f", "-x-a-b-c-d-e--f"},
		{"emoji = két UTF-16 egység", "/x/a😀b", "-x-a--b"},
		{"windows", `C:\Users\varad\Develop\Amber`, "C--Users-varad-Develop-Amber"},
		{"windows szóköz, ékezet, pont", `C:\Users\Gábor\Saját mappa\proj.v2`, "C--Users-G-bor-Saj-t-mappa-proj-v2"},
		{"windows kisbetűs meghajtó", `d:\work\x`, "d--work-x"},
		{"UNC", `\\nas\share\proj`, "--nas-share-proj"},
		// Valós Claude Code kimenet (2.1.329), lásd docs/session-format.md.
		{"hosszú: csonkolás + hash", long,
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
		t.Errorf("200 karakternél még nem szabad csonkolni, got len %d", len(got))
	}
	got := EncodeCwd(exact + "b")
	if !strings.HasPrefix(got, "-"+strings.Repeat("a", maxEncodedLen-1)+"-") {
		t.Errorf("201 karakternél csonkolás + hash kell, got %q", got)
	}
}
