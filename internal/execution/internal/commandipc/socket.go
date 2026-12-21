package commandipc

import (
	"errors"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func Connection(file *os.File) (*net.UnixConn, error) {
	connection, err := net.FileConn(file)
	closeErr := file.Close()
	if err != nil {
		return nil, errors.Join(err, closeErr)
	}
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok || closeErr != nil {
		return nil, errors.Join(errors.New("native command IPC requires a Unix connection"), closeErr, connection.Close())
	}
	return unixConnection, nil
}

func SocketPair() (*net.UnixConn, *os.File, error) {
	// Darwin has no SOCK_CLOEXEC flag. Match Go's fork/exec boundary so no
	// concurrent child can inherit either endpoint during flag installation.
	syscall.ForkLock.RLock()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		syscall.ForkLock.RUnlock()
		return nil, nil, err
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	syscall.ForkLock.RUnlock()
	parent := os.NewFile(uintptr(fds[0]), "native-command-parent")
	child := os.NewFile(uintptr(fds[1]), "native-command-child")
	connection, err := Connection(parent)
	if err != nil {
		return nil, nil, errors.Join(err, child.Close())
	}
	return connection, child, nil
}
