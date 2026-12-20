package maintenancewake

import (
	"os"
)

// remoteTaskCapturePending is a registered observer that only opens a file
// read-only: no mutation.
func remoteTaskCapturePending(path string) (bool, error) {
	file, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return false, err
	}
	return true, file.Close()
}

// CapturePending keeps remoteTaskCapturePending referenced.
func CapturePending(path string) (bool, error) { return remoteTaskCapturePending(path) }
