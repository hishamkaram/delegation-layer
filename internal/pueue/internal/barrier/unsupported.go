//go:build !darwin && !linux

package barrier

import (
	"errors"
	"os"
)

func File(*os.File) error {
	return errors.New("private supervisor durability is unsupported on this platform")
}

func Dir(string) error {
	return errors.New("private supervisor durability is unsupported on this platform")
}
