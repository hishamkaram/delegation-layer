//go:build darwin

package diskbarrier

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// BarrierFile issues one F_FULLFSYNC. os.File.Sync is the same call on
// darwin, except that it falls back to fsync where the volume lacks support;
// a barrier fails there instead.
func BarrierFile(f *os.File) error {
	if _, err := unix.FcntlInt(f.Fd(), unix.F_FULLFSYNC, 0); err != nil {
		return fmt.Errorf("full fsync file %s: %w", f.Name(), err)
	}
	return nil
}
