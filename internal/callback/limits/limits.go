// Package limits decides which programs a person may ask Delegate to run and
// for how long. Each caller words its own refusal.
package limits

import (
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	MaxTimeout    = time.Minute
	maxPathLength = 4096
)

// CleanAbsolutePath refuses a path that depends on a working directory.
func CleanAbsolutePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && len(path) <= maxPathLength
}

// PlainPath refuses control characters, which could forge output lines.
func PlainPath(path string) bool { return !strings.ContainsFunc(path, unicode.IsControl) }

func ValidTimeout(timeout time.Duration) bool { return timeout > 0 && timeout <= MaxTimeout }
