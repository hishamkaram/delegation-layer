//go:build linux || darwin

package directory

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// DirectoryIdentity is an observation used to refuse replacement of an owned
// download directory. It is not a permanent identity across remounts or reboot.
type DirectoryIdentity struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

func statRoot(root *os.Root) (os.FileInfo, error) {
	file, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	info, statErr := file.Stat()
	return info, errors.Join(statErr, file.Close())
}

func ObserveDirectory(root *os.Root) (DirectoryIdentity, error) {
	info, err := statRoot(root)
	if err != nil {
		return DirectoryIdentity{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ino == 0 {
		return DirectoryIdentity{}, fmt.Errorf("directory native identity unavailable")
	}
	return DirectoryIdentity{Device: uint64(stat.Dev), Inode: stat.Ino}, nil
}

// RequirePrivateDirectory validates the local byte owner's native permissions.
func RequirePrivateDirectory(root *os.Root) error {
	info, err := statRoot(root)
	if err != nil {
		return err
	}
	native, ok := info.Sys().(*syscall.Stat_t)
	if !ok || native.Uid != uint32(os.Geteuid()) || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("directory must be private and owned by the current user")
	}
	return nil
}
