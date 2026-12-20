//go:build linux

package barrier

import (
	"errors"
	"fmt"
	"os"
)

func File(file *os.File) error {
	return file.Sync()
}

func Dir(path string) (resultErr error) {
	directory, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open private supervisor directory barrier: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	return File(directory)
}
