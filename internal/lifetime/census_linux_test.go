//go:build linux

package lifetime

import (
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/ownership"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
)

func TestLinuxReapedZombieSnapshotRemainsOwnershipBridge(t *testing.T) {
	owner, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	zombiePID := 42001
	childPID := 42002
	entries := []procstat.Record{
		{
			PID: owner.PID(), ParentPID: 1, PGID: 42000, SessionID: 42000, StartToken: owner.StartToken(),
		},
		{
			PID: zombiePID, ParentPID: owner.PID(), PGID: zombiePID, SessionID: zombiePID, StartToken: "linux:zombie", Zombie: true,
		},
		{
			PID: childPID, ParentPID: zombiePID, PGID: childPID, SessionID: childPID, StartToken: "linux:child",
		},
	}
	kept, err := reapOwnedLinuxZombiesWith(&owner, nil, entries, func(pid int) (int, error) {
		if pid != zombiePID {
			t.Fatalf("waited PID = %d, want %d", pid, zombiePID)
		}
		return pid, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshots := make([]ownership.Snapshot, 0, len(kept))
	for _, entry := range kept {
		snapshots = append(snapshots, linuxCensusSnapshot(entry))
	}
	refs, err := ownership.Discover(nil, nil, &owner, nil, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].PID() != childPID {
		t.Fatalf("ownership bridge refs = %#v, want child PID %d", refs, childPID)
	}
}
