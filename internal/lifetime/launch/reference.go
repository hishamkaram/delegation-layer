package launch

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// LaunchRef is an immutable identity observed immediately after a command
// starts. PGID is zero for cgroup launches and positive for process-group
// launches.
type LaunchRef struct {
	pid        int
	startToken string
	pgid       int
}

// NewLaunchRef is useful when reopening a process-group scope from persisted
// launch evidence. Identity is checked against the live process before any
// destructive operation.
func NewLaunchRef(pid int, startToken string, pgid int) (LaunchRef, error) {
	ref := LaunchRef{pid: pid, startToken: startToken, pgid: pgid}
	if err := Validate(ref); err != nil {
		return LaunchRef{}, err
	}
	return ref, nil
}

func (r LaunchRef) PID() int           { return r.pid }
func (r LaunchRef) StartToken() string { return r.startToken }
func (r LaunchRef) PGID() int          { return r.pgid }

func Validate(ref LaunchRef) error {
	if ref.pid <= 0 || ref.startToken == "" || strings.ContainsRune(ref.startToken, '\x00') || ref.pgid < 0 {
		return scopeerr.ErrInvalidLaunchRef
	}
	return nil
}
