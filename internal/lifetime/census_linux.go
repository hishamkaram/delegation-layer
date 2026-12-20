//go:build linux

package lifetime

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/ownership"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/proccensus"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

var processCensus = proccensus.New(procfs.Scan)

func reapOwnedLinuxZombies(owner *processidentity.ProcessRef, anchors []processidentity.ProcessRef, entries []procstat.Record) ([]procstat.Record, error) {
	return reapOwnedLinuxZombiesWith(owner, anchors, entries, func(pid int) (int, error) {
		waited, err := unix.Wait4(pid, nil, unix.WNOHANG, nil)
		return waited, err
	})
}

func reapOwnedLinuxZombiesWith(
	owner *processidentity.ProcessRef,
	anchors []processidentity.ProcessRef,
	entries []procstat.Record,
	wait func(int) (int, error),
) ([]procstat.Record, error) {
	if owner == nil || owner.PID() != os.Getpid() {
		return entries, nil
	}
	if wait == nil {
		return nil, fmt.Errorf("%w: Linux zombie reaper is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	present, token, err := hostprocess.Live(owner.PID())
	if err != nil || !present || token != owner.StartToken() {
		return nil, errors.Join(fmt.Errorf("%w: Linux process-scope owner identity changed", scopeerr.ErrUnverifiableLaunch), err)
	}
	infrastructure := ownership.Infrastructure(owner, anchors)
	kept := make([]procstat.Record, 0, len(entries))
	for _, entry := range entries {
		snapshot := linuxCensusSnapshot(entry)
		if !linuxZombieNeedsReap(snapshot, owner, infrastructure) {
			kept = append(kept, entry)
			continue
		}
		keep, reapErr := reapLinuxZombieEntry(snapshot, wait)
		if reapErr != nil {
			return nil, reapErr
		}
		if keep {
			kept = append(kept, entry)
		}
	}
	return kept, nil
}

func linuxZombieNeedsReap(snapshot ownership.Snapshot, owner *processidentity.ProcessRef, infrastructure []processidentity.ProcessRef) bool {
	return snapshot.Zombie && snapshot.ParentPID == owner.PID() && !ownership.IsInfrastructure(snapshot, infrastructure)
}

func reapLinuxZombieEntry(snapshot ownership.Snapshot, wait func(int) (int, error)) (bool, error) {
	waited, waitErr := wait(snapshot.PID)
	if waitErr == nil && waited == snapshot.PID {
		// Keep the immutable zombie observation as an ancestry bridge. Its
		// launch reference is deliberately omitted later, but descendants
		// reparented through this zombie still need its PPID edge.
		return true, nil
	}
	if errors.Is(waitErr, unix.ECHILD) || errors.Is(waitErr, unix.ESRCH) || waitErr == nil {
		return true, nil
	}
	return false, fmt.Errorf("reap adopted Linux process %d: %w", snapshot.PID, waitErr)
}

func (s *processGroupScope) discoverProcessScopeLaunches(
	ctx context.Context,
	roots []launchidentity.LaunchRef,
	retained []launchidentity.LaunchRef,
	owner *processidentity.ProcessRef,
	anchors []processidentity.ProcessRef,
	pendingStart bool,
) ([]launchidentity.LaunchRef, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if len(roots) == 0 && len(retained) == 0 && owner == nil && !pendingStart {
		return nil, nil
	}
	if pendingStart && owner == nil {
		return nil, fmt.Errorf("%w: pending process-scope start has no live owner", scopeerr.ErrUnverifiableLaunch)
	}
	entries, err := processCensus.Observe(ctx)
	if err != nil {
		return nil, err
	}
	// Only defer the consuming wait. Keep the entire topology for owner
	// validation, ancestry, signaling and the live-process empty proof.
	if !s.directWaitPending {
		entries, err = reapOwnedLinuxZombies(owner, anchors, entries)
		if err != nil {
			return nil, err
		}
	}
	snapshots := make([]ownership.Snapshot, 0, len(entries))
	for _, entry := range entries {
		snapshots = append(snapshots, linuxCensusSnapshot(entry))
	}
	return ownership.Discover(roots, retained, owner, anchors, snapshots)
}

func linuxCensusSnapshot(record procstat.Record) ownership.Snapshot {
	return ownership.Snapshot{PID: record.PID, ParentPID: record.ParentPID, PGID: record.PGID, SessionID: record.SessionID, StartToken: record.StartToken, Zombie: record.Zombie}
}
