//go:build darwin

package barrier

import (
	"os"

	"golang.org/x/sys/unix"
)

// File issues one F_FULLFSYNC. os.File.Sync is the same call on
// darwin, except that it falls back to fsync where the volume lacks support;
// a barrier fails there instead.
func File(file *os.File) error {
	_, err := unix.FcntlInt(file.Fd(), unix.F_FULLFSYNC, 0)
	return err
}
