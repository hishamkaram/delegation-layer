//go:build darwin

package lifetime

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/darwinproc"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/placementobs"
	"golang.org/x/sys/unix"
)

func ObserveFixturePlacement(ctx context.Context, pid int, scope string) (placementobs.Observation, error) {
	result := placementobs.Observation{PID: pid}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	process, err := darwinproc.Kinfo(pid)
	if err != nil || process == nil {
		return result, err
	}
	snapshot, present, err := snapshotDarwinProcess(ctx, scope, *process, uint32(unix.Geteuid()), true)
	if err != nil || !present {
		return result, err
	}
	result.Present, result.StartToken = !snapshot.Zombie, snapshot.StartToken
	result.ParentPID, result.GroupID, result.SessionID = snapshot.ParentPID, snapshot.PGID, snapshot.SessionID
	result.ScopeMarked = snapshot.ScopeMarked
	return result, nil
}
