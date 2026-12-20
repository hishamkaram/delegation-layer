package privatemode

import (
	"os"
	"syscall"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

func Directory(info os.FileInfo, uid int, strict bool) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || stat.Uid != uint32(uid) || info.Mode().Perm()&0o022 != 0 || strict && info.Mode().Perm() != 0o700 {
		return servicedef.ErrConfiguration
	}
	return nil
}

func Unit(info os.FileInfo, uid int) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || stat.Uid != uint32(uid) || stat.Nlink != 1 {
		return servicedef.ErrForeignService
	}
	return nil
}
