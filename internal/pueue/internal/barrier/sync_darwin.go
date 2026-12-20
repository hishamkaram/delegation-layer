//go:build darwin

package barrier

import (
	"errors"
	"fmt"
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

func Dir(path string) (resultErr error) {
	directory, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open private supervisor directory barrier: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	// F_FULLFSYNC requests a device-level flush for buffered file data. Keep
	// directory metadata durability on the directory's fsync barrier here.
	return directory.Sync()
}
