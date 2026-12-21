package sockets

import (
	"os"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"golang.org/x/sys/unix"
)

func Observe(path string) (unix.Stat_t, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return stat, err
	}
	if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFSOCK || stat.Ino == 0 || int64(stat.Uid) != int64(os.Geteuid()) {
		return stat, infraorigin.ErrIdentity
	}
	return stat, nil
}
