package replacement

import (
	"os"

	"golang.org/x/sys/unix"
)

// CheckPermissions conservatively declines all extended attributes, including
// POSIX ACLs and security labels, which mode bits do not represent.
func CheckPermissions(file *os.File) error {
	size, err := unix.Flistxattr(int(file.Fd()), nil)
	if err != nil {
		return err
	}
	if size != 0 {
		return os.ErrPermission
	}
	return nil
}
