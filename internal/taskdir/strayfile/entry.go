package strayfile

import (
	"os"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"

	"golang.org/x/sys/unix"
)

// BesideIdentities reports whether the entry name of dir is a stray file. dir
// is an open folder that holds only directories named by identities, so a
// regular file with any other name cannot be hidden work. An error means that
// the type is unknown, which is no permission to skip the entry.
func BesideIdentities(dir *os.File, name string) (bool, error) {
	if recordid.ValidateTaskID(name) == nil {
		return false, nil
	}
	return regular(dir, name)
}

// Foreign reports whether the entry name of the open record folder dir is a
// regular file that Delegate can never have written there. An entry whose type
// cannot be read is not foreign, so the reader of that folder still judges it.
func Foreign(dir *os.File, name string) bool {
	if !ForeignName(name) {
		return false
	}
	file, err := regular(dir, name)
	return err == nil && file
}

// Drop removes the foreign files of the open record folder dir from names.
func Drop(dir *os.File, names []string) []string {
	return slices.DeleteFunc(names, func(name string) bool { return Foreign(dir, name) })
}

// regular reads the type of an entry without following a link or opening it.
func regular(dir *os.File, name string) (bool, error) {
	var stat unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return false, err
	}
	return privatestat.HasType(&stat, false), nil
}
