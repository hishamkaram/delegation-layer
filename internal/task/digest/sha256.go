package digest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
)

// ComputeSHA256 computes the lowercase hex-encoded SHA-256 digest of data.
func ComputeSHA256(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

var hex64Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidateSHA256 verifies that s is exactly 64 lowercase hexadecimal characters.
func ValidateSHA256(s string) error {
	if !hex64Pattern.MatchString(s) {
		return errors.New("invalid SHA-256 digest: must be exactly 64 lowercase hex characters")
	}
	return nil
}
