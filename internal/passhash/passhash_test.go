package passhash

import "testing"

func TestHashVerify(t *testing.T) {
	h, err := Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !Verify("correct horse battery", h) || Verify("correct horse batterx", h) || Verify("", h) {
		t.Error("verify")
	}
	h2, _ := Hash("correct horse battery")
	if h == h2 {
		t.Error("salt must differ")
	}
	if _, err := Hash("short"); err == nil {
		t.Error("too short")
	}
	for _, bad := range []string{"", "x", "pbkdf2-sha256$1$a$b", "md5$1$a$b", "pbkdf2-sha256$0$AAAA$AAAA"} {
		if Verify("x", bad) {
			t.Errorf("garbage hash %q verified", bad)
		}
	}
}
