// Package stimulus supplies fixed, self-directed interruptions for test
// subprocesses. It never accepts a signal number or a target process.
package stimulus

import (
	"fmt"
	"io"
)

const trigger = 'T'

// Trigger requests one interruption over the fixture's private stdin pipe.
// The parent still owns closing the pipe and observing the actual wait status.
func Trigger(w io.Writer) error {
	n, err := w.Write([]byte{trigger})
	if err != nil {
		return fmt.Errorf("write interruption trigger: %w", err)
	}
	if n != 1 {
		return io.ErrShortWrite
	}
	return nil
}
