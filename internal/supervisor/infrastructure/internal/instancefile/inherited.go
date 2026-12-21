package instancefile

import (
	"os"
	"path/filepath"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

// MatchInherited observes the fixed descriptor before adoption. It neither
// changes a foreign descriptor nor establishes that a flock is held.
func MatchInherited(root string) error {
	var descriptor, visible unix.Stat_t
	if err := unix.Fstat(3, &descriptor); err != nil {
		return err
	}
	if uint32(descriptor.Mode)&unix.S_IFMT != unix.S_IFREG {
		return infraorigin.ErrIdentity
	}
	if err := unix.Lstat(filepath.Join(root, Name), &visible); err != nil {
		return err
	}
	if privatestat.Check(&visible, os.Geteuid(), false) != privatestat.Accepted || uint32(visible.Mode)&unix.S_IFMT != unix.S_IFREG || descriptor.Dev != visible.Dev || descriptor.Ino != visible.Ino {
		return infraorigin.ErrIdentity
	}
	return nil
}
