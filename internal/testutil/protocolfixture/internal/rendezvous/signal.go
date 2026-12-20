package rendezvous

import (
	"errors"
	"fmt"
	"os"
	"time"
)

func Signal(path, msg string) error {
	if path == "" {
		return nil
	}
	return os.WriteFile(path, []byte(fmt.Sprintf("%d:%s\n", os.Getpid(), msg)), 0o600)
}

func WaitForFile(filePath string, timeout time.Duration) error {
	if filePath == "" {
		return nil
	}
	start := time.Now()
	for {
		if _, err := os.Stat(filePath); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if time.Since(start) > timeout {
			return fmt.Errorf("timeout waiting for file: %s", filePath)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
