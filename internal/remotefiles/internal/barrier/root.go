//go:build linux || darwin

package barrier

import (
	"errors"
	"os"
	"syscall"
)

func Directory(root *os.Root, name string) (resultErr error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	return f.Sync()
}
