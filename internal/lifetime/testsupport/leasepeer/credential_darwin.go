package leasepeer

import (
	"errors"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

func Verify(connection *net.UnixConn, pid int) error {
	raw, err := connection.SyscallConn()
	if err != nil {
		return err
	}
	var peer int
	var credential *unix.Xucred
	var socketErr error
	controlErr := raw.Control(func(fd uintptr) {
		var pidErr, credErr error
		peer, pidErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		credential, credErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		socketErr = errors.Join(pidErr, credErr)
	})
	if err = errors.Join(controlErr, socketErr); err != nil {
		return err
	}
	if peer != pid || credential == nil || credential.Version != 0 || credential.Uid != uint32(os.Geteuid()) {
		return errors.New("gate peer on Darwin differs from exact owned CLI")
	}
	return nil
}
