package privatestat

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCheckPrivateStatDecisions(t *testing.T) {
	uid := uint32(os.Geteuid())
	cases := map[string]struct {
		stat      unix.Stat_t
		directory bool
		want      Verdict
	}{
		"private file":       {stat: unix.Stat_t{Mode: unix.S_IFREG | 0o600, Uid: uid}, want: Accepted},
		"private directory":  {stat: unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Uid: uid}, directory: true, want: Accepted},
		"other owner":        {stat: unix.Stat_t{Mode: unix.S_IFREG | 0o600, Uid: uid + 1}, want: UnsafeOwnerOrMode},
		"group readable":     {stat: unix.Stat_t{Mode: unix.S_IFREG | 0o640, Uid: uid}, want: UnsafeOwnerOrMode},
		"read only":          {stat: unix.Stat_t{Mode: unix.S_IFREG | 0o400, Uid: uid}, want: UnsafeOwnerOrMode},
		"setuid file":        {stat: unix.Stat_t{Mode: unix.S_IFREG | unix.S_ISUID | 0o600, Uid: uid}, want: UnsafeOwnerOrMode},
		"setgid directory":   {stat: unix.Stat_t{Mode: unix.S_IFDIR | unix.S_ISGID | 0o700, Uid: uid}, directory: true, want: UnsafeOwnerOrMode},
		"sticky directory":   {stat: unix.Stat_t{Mode: unix.S_IFDIR | unix.S_ISVTX | 0o700, Uid: uid}, directory: true, want: UnsafeOwnerOrMode},
		"file mode on dir":   {stat: unix.Stat_t{Mode: unix.S_IFDIR | 0o600, Uid: uid}, directory: true, want: UnsafeOwnerOrMode},
		"directory not file": {stat: unix.Stat_t{Mode: unix.S_IFDIR | 0o600, Uid: uid}, want: UnexpectedType},
		"file not directory": {stat: unix.Stat_t{Mode: unix.S_IFREG | 0o700, Uid: uid}, directory: true, want: UnexpectedType},
		"symlink":            {stat: unix.Stat_t{Mode: unix.S_IFLNK | 0o600, Uid: uid}, want: UnexpectedType},
		"fifo":               {stat: unix.Stat_t{Mode: unix.S_IFIFO | 0o600, Uid: uid}, want: UnexpectedType},
		"owner judged first": {stat: unix.Stat_t{Mode: unix.S_IFDIR | 0o644, Uid: uid}, want: UnsafeOwnerOrMode},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := Check(&tc.stat, os.Geteuid(), tc.directory); got != tc.want {
				t.Fatalf("verdict %d, want %d", got, tc.want)
			}
		})
	}
}
