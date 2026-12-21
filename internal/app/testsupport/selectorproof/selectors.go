package selectorproof

import (
	"fmt"
	"strings"
	"testing"
)

// Count reports only a count so a failure never prints environment
// entries or host paths; the equality assertion itself carries the comparison.
func Count(values []string) string {
	return fmt.Sprintf("%d entries", len(values))
}

// RequireAbsent reports the leaking selector's position in paths and the
// entry index, never the entry itself.
func RequireAbsent(t *testing.T, label string, values, paths []string) {
	t.Helper()
	for valueIndex, value := range values {
		for pathIndex, path := range paths {
			if strings.Contains(value, path) {
				t.Fatalf("%s entry %d leaked caller selector #%d", label, valueIndex, pathIndex)
			}
		}
	}
}

// Require reports only whether some entry carries the selector.
func Require(t *testing.T, label string, values []string, path string) {
	t.Helper()
	for _, value := range values {
		if strings.Contains(value, path) {
			return
		}
	}
	t.Fatalf("%s does not carry the caller selector (%s)", label, Count(values))
}
