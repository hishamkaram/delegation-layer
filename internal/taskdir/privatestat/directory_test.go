package privatestat_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"

	"golang.org/x/sys/unix"
)

// Identity binds the recorded inode and the parent observed now. A volume
// whose device number changed after a restart still matches; a replaced
// directory, a non-directory or a directory on another filesystem does not.
func TestRetirementIdentityUsesTheCurrentParentDevice(t *testing.T) {
	const inode = 42
	// Device values are untyped constants: unix.Stat_t.Dev is int32 on darwin
	// and uint64 on linux, so a conversion would not compile on both.
	parent := &unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Dev: 9, Ino: 7}
	for name, tc := range map[string]struct {
		entry, parent *unix.Stat_t
		want          bool
	}{
		"recorded inode under the current parent device": {&unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Dev: 9, Ino: inode}, parent, true},
		"replaced directory":                             {&unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Dev: 9, Ino: inode + 1}, parent, false},
		"other filesystem":                               {&unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Dev: 8, Ino: inode}, parent, false},
		"not a directory":                                {&unix.Stat_t{Mode: unix.S_IFREG | 0o600, Dev: 9, Ino: inode}, parent, false},
	} {
		if got := privatestat.DirectoryMatches(tc.entry, tc.parent, inode); got != tc.want {
			t.Errorf("%s: identity match = %t, want %t", name, got, tc.want)
		}
	}
}
