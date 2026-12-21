// Package ownerpath selects the test binary for Pueue's installed owner roles.
package ownerpath

import (
	"os"
	"testing"
)

// Executable resolves the running image independently of argv and child cwd.
func Executable(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return path
}
