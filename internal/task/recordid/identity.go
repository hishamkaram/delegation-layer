package recordid

import (
	"errors"
	"regexp"
)

var (
	ErrInvalidTaskID = errors.New("invalid task ID: must be exactly 32 lowercase hex characters")
	ErrInvalidRootID = errors.New("invalid root ID: must be exactly 32 lowercase hex characters")
)

var hexPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidateTaskID verifies that id is exactly 32 lowercase hexadecimal characters.
func ValidateTaskID(id string) error {
	if !hexPattern.MatchString(id) {
		return ErrInvalidTaskID
	}
	return nil
}

// ValidateRootID verifies that id is exactly 32 lowercase hexadecimal characters.
func ValidateRootID(id string) error {
	if !hexPattern.MatchString(id) {
		return ErrInvalidRootID
	}
	return nil
}
