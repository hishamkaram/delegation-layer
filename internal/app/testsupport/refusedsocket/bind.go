package refusedsocket

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

func Bind(t *testing.T, path string) *os.File {
	t.Helper()
	// Never listen: a descriptor retained across another fork must not keep
	// this fixture endpoint accepting connections after its creator closes it.
	// Darwin needs the fork gate while installing close-on-exec.
	syscall.ForkLock.RLock()
	descriptor, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(descriptor)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	socket := os.NewFile(uintptr(descriptor), "refused-endpoint")
	t.Cleanup(func() {
		if closeErr := socket.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			t.Error(closeErr)
		}
	})
	if err = syscall.Bind(descriptor, &syscall.SockaddrUnix{Name: path}); err != nil {
		t.Fatal(err)
	}
	return socket
}
