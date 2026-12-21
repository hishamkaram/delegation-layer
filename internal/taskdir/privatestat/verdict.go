package privatestat

import (
	"golang.org/x/sys/unix"
)

// Verdict is the private-state decision over one stat result.
type Verdict uint8

const (
	// Accepted: owned by the effective user, exactly the private
	// mode, and the expected type.
	Accepted Verdict = iota
	// UnsafeOwnerOrMode: another owner, a permission other than
	// exactly 0600 for a file or 0700 for a directory, or a setuid, setgid, or
	// sticky bit.
	UnsafeOwnerOrMode
	// UnexpectedType: not the expected regular file or directory.
	UnexpectedType
)

// Check decides whether stat describes private state of the
// expected kind owned by effective user euid. Owner and mode are judged before
// type. Callers keep their own observation (Fstat or Lstat) and their own
// errors for each verdict.
func Check(stat *unix.Stat_t, euid int, directory bool) Verdict {
	// Stat_t.Mode is uint16 on Darwin and uint32 on Linux; widening is exact.
	mode := uint32(stat.Mode)
	kind, perm := uint32(unix.S_IFREG), uint32(0o600)
	if directory {
		kind, perm = unix.S_IFDIR, 0o700
	}
	if int64(stat.Uid) != int64(euid) || mode&0o7777 != perm {
		return UnsafeOwnerOrMode
	}
	if mode&unix.S_IFMT != kind {
		return UnexpectedType
	}
	return Accepted
}
