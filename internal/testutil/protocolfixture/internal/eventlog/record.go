package eventlog

import (
	"errors"
	"fmt"
	"io"
	"os"
)

func Record(path, event, taskID string) error {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	entry := fmt.Sprintf("%d:%s:%s\n", os.Getpid(), event, taskID)
	n, writeErr := io.WriteString(f, entry)
	if writeErr == nil && n != len(entry) {
		writeErr = io.ErrShortWrite
	}
	return errors.Join(writeErr, f.Close())
}
