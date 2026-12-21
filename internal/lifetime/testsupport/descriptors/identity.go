//go:build linux || darwin

package descriptors

import (
	"os"

	"golang.org/x/sys/unix"
)

type FileID struct{ Device, Inode uint64 }

func Identity(file *os.File) (FileID, error) {
	var stat unix.Stat_t
	err := unix.Fstat(int(file.Fd()), &stat)
	return FileID{Device: uint64(stat.Dev), Inode: stat.Ino}, err
}
