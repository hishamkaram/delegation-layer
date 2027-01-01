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

// HasType reports whether stat is a directory, or else a regular file.
func HasType(stat *unix.Stat_t, directory bool) bool {
	kind := uint32(unix.S_IFREG)
	if directory {
		kind = unix.S_IFDIR
	}
	return uint32(stat.Mode)&unix.S_IFMT == kind
}

// Check decides whether stat describes private state of the
// expected kind owned by effective user euid. Owner and mode are judged before
// type. Callers keep their own observation (Fstat or Lstat) and their own
// errors for each verdict.
func Check(stat *unix.Stat_t, euid int, directory bool) Verdict {
	// Stat_t.Mode is uint16 on Darwin and uint32 on Linux; widening is exact.
	mode := uint32(stat.Mode)
	perm := uint32(0o600)
	if directory {
		perm = 0o700
	}
	if int64(stat.Uid) != int64(euid) || mode&0o7777 != perm {
		return UnsafeOwnerOrMode
	}
	if !HasType(stat, directory) {
		return UnexpectedType
	}
	return Accepted
}
