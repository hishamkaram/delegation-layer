package environment

import (
	"errors"
	"fmt"
	"strings"
)

// ValidateEnvironment checks the bounded nonsecret environment persisted with
// a prepared task. A nil or empty environment preserves compatibility with
// records written before task environments became explicit.
func ValidateEnvironment(values []string) error {
	seen := make(map[string]struct{}, len(values))
	for _, entry := range values {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" || strings.ContainsRune(key, '\x00') || strings.ContainsRune(value, '\x00') {
			return errors.New("environment entries must be nonempty key-value pairs without NUL bytes")
		}
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate environment key %q", key)
		}
		seen[key] = struct{}{}
	}
	return nil
}
