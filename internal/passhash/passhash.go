// Package passhash stores passwords as salted PBKDF2-HMAC-SHA256 hashes (standard library only).
package passhash

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// iterations follows the OWASP recommendation for PBKDF2-HMAC-SHA256. A login takes ~100 ms on a Pi 4.
const iterations = 600_000

// MinLength is the shortest password Hash accepts.
const MinLength = 10

var enc = base64.RawStdEncoding

// Hash returns "pbkdf2-sha256$<iterations>$<salt>$<hash>".
func Hash(password string) (string, error) {
	if len(password) < MinLength {
		return "", fmt.Errorf("the password must be at least %d characters", MinLength)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// Verify reports whether the password matches the stored hash.
func Verify(password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		return false
	}
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
