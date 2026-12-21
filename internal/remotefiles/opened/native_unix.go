//go:build linux || darwin

package opened

import (
	"fmt"
	"os"
	"syscall"
)

func requireLinks(info os.FileInfo, links uint64) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("native file link count is unavailable")
	}
	if uint64(stat.Nlink) != links {
		return fmt.Errorf("hard-linked files are unsupported")
	}
	return nil
}

func openReadOnly(root *os.Root, name string) (*os.File, error) {
	// A concurrent FIFO replacement must not block before the opened native
	// facts can be checked. O_NONBLOCK has no effect on regular file reads.
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func openWriteOnly(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
