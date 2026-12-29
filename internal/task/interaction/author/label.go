// Package author owns the label that names who wrote an interaction message.
// A label is advisory text from the sender, never proof of identity.
package author

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxBytes bounds one label.
	MaxBytes = 128

	// CLI, TUI and Gateway name the surface a message came through when its
	// sender chose no label.
	CLI     = "cli"
	TUI     = "tui"
	Gateway = "gateway"

	// NotRecorded is the diagnostic code of a message delivered without its
	// label, because the task's runner or machine cannot store one.
	NotRecorded = "author_not_recorded"
)

const unknown = "unknown author"

var ErrInvalid = errors.New("author label must be 1 to 128 bytes of valid text without control characters or outer spaces")

// Validate accepts an absent label: messages from the previous release have none.
func Validate(label string) error {
	if label == "" {
		return nil
	}
	if len(label) > MaxBytes || !utf8.ValidString(label) || strings.TrimSpace(label) != label || strings.ContainsFunc(label, unicode.IsControl) {
		return ErrInvalid
	}
	return nil
}

// Display names the author for a person. The placeholder is never stored.
func Display(label string) string {
	if label == "" {
		return unknown
	}
	return label
}

// IsSurface reports whether label only names a surface, so a message saved
// without a label may be the same message.
func IsSurface(label string) bool {
	return label == CLI || label == TUI || label == Gateway
}
