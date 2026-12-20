//go:build linux || darwin

package pidfixture

import (
	"os"
	"strconv"
)

// Publish closes the complete payload before atomically exposing its
// final name. Readers must never observe the empty create-before-write window
// that race instrumentation can make visible.
func Publish(path string, pid int) error {
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
