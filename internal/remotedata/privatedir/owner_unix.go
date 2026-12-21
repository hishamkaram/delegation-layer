//go:build linux || darwin

package privatedir

import (
	"fmt"
	"os"
	"syscall"
)

func Validate(info os.FileInfo) error {
	native, ok := info.Sys().(*syscall.Stat_t)
	if !ok || native.Uid != uint32(os.Geteuid()) || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("remote data directory must be private and owned by the current user")
	}
	return nil
}
