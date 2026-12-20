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
	var peer *unix.Ucred
	var socketErr error
	controlErr := raw.Control(func(fd uintptr) { peer, socketErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if err = errors.Join(controlErr, socketErr); err != nil {
		return err
	}
	if peer == nil || int(peer.Pid) != pid || peer.Uid != uint32(os.Geteuid()) {
		return errors.New("native gate peer differs from exact owned CLI")
	}
	return nil
}
