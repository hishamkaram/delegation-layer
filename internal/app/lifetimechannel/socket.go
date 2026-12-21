package lifetimechannel

import (
	"errors"
	"net"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"golang.org/x/sys/unix"
)

const ChildFD = 3

func Close(connection net.Conn) error {
	if connection == nil {
		return nil
	}
	err := connection.Close()
	if errors.Is(err, net.ErrClosed) || errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}

func Pair() (net.Conn, *os.File, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, nil, err
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	parentFile := os.NewFile(uintptr(fds[0]), "delegate-lifetime-parent")
	childFile := os.NewFile(uintptr(fds[1]), "delegate-lifetime-child")
	if parentFile == nil || childFile == nil {
		var closeErr error
		if parentFile != nil {
			closeErr = errors.Join(closeErr, parentFile.Close())
		} else {
			closeErr = errors.Join(closeErr, unix.Close(fds[0]))
		}
		if childFile != nil {
			closeErr = errors.Join(closeErr, childFile.Close())
		} else {
			closeErr = errors.Join(closeErr, unix.Close(fds[1]))
		}
		return nil, nil, prooferr.Classify(task.ErrEvidenceFault, closeErr)
	}
	parentConnection, err := net.FileConn(parentFile)
	closeErr := parentFile.Close()
	if err != nil || closeErr != nil {
		if parentConnection != nil {
			closeErr = errors.Join(closeErr, parentConnection.Close())
		}
		return nil, nil, errors.Join(err, closeErr, childFile.Close())
	}
	return parentConnection, childFile, nil
}

func FromFD(fd int) (net.Conn, error) {
	if fd < 3 {
		return nil, task.ErrEvidenceFault
	}
	file := os.NewFile(uintptr(fd), "delegate-lifetime-control")
	if file == nil {
		return nil, task.ErrEvidenceFault
	}
	conn, connErr := net.FileConn(file)
	closeErr := file.Close()
	if connErr != nil || closeErr != nil {
		if conn != nil {
			closeErr = errors.Join(closeErr, conn.Close())
		}
		return nil, errors.Join(connErr, closeErr)
	}
	return conn, nil
}
