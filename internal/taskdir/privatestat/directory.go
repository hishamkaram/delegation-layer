package privatestat

import (
	"golang.org/x/sys/unix"
)

// DirectoryMatches compares the recorded inode with a directory
// observed below parent. Device numbers are compared only with the parent
// observed now, never with a recorded device: a rename keeps the filesystem,
// and an unchanged volume may get a new device number after a restart.
func DirectoryMatches(stat, parent *unix.Stat_t, inode uint64) bool {
	return stat.Mode&unix.S_IFMT == unix.S_IFDIR && stat.Dev == parent.Dev && uint64(stat.Ino) == inode
}
