//go:build linux || darwin

package exitwatch

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// Only the native syscall's bare EINTR reports an interrupted, undelivered
// event here. Wrapped/joined errors retain their independent fault ownership.
func shutdownLeaseBareInterrupt(err error) bool {
	var native syscall.Errno
	if !errors.As(err, &native) || !errors.Is(native, unix.EINTR) || errors.Unwrap(err) != nil {
		return false
	}
	_, joined := err.(interface{ Unwrap() []error })
	return !joined
}
