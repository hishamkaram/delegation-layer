//go:build linux || darwin

package reclaim

import (
	"errors"
	"os"
	"syscall"
)

func removeEmpty(parent *os.Root, name string) error {
	err := parent.Remove(name)
	if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
