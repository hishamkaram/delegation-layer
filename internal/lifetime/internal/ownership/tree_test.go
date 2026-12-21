//go:build linux || darwin

package ownership

import (
	"errors"
	"testing"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestDiscoverOwnedProcessLaunchesCrossesNestedGroupsAndSessions(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(100, "root", 100)
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []Snapshot{
		{PID: 100, ParentPID: 10, PGID: 100, SessionID: 100, StartToken: "root"},
		{PID: 101, ParentPID: 100, PGID: 101, SessionID: 100, StartToken: "child-group"},
		{PID: 102, ParentPID: 101, PGID: 102, SessionID: 102, StartToken: "child-session"},
		{PID: 103, ParentPID: 102, PGID: 103, SessionID: 102, StartToken: "grandchild-group"},
		{PID: 200, ParentPID: 10, PGID: 200, SessionID: 200, StartToken: "unrelated"},
	}

	refs, err := discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]int{100: 100, 101: 101, 102: 102, 103: 103}
	if len(refs) != len(want) {
		t.Fatalf("discovered refs = %#v, want %d owned processes", refs, len(want))
	}
	for _, ref := range refs {
		pgid, exists := want[ref.PID()]
		if !exists || ref.PGID() != pgid {
			t.Fatalf("unexpected discovered ref: pid=%d pgid=%d", ref.PID(), ref.PGID())
		}
		delete(want, ref.PID())
	}
	if len(want) != 0 {
		t.Fatalf("missing discovered refs: %#v", want)
	}
}

func TestDiscoverOwnedProcessLaunchesDoesNotClaimSharedCallerSession(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(100, "root", 200)
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []Snapshot{
		{PID: 100, ParentPID: 10, PGID: 200, SessionID: 50, StartToken: "root"},
		{PID: 20, ParentPID: 1, PGID: 50, SessionID: 50, StartToken: "caller"},
		{PID: 21, ParentPID: 20, PGID: 50, SessionID: 50, StartToken: "caller-child"},
	}

	refs, err := discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0] != root {
		t.Fatalf("shared-session refs = %#v, want only the durable root", refs)
	}
}

func TestDiscoverOwnedProcessLaunchesRetainsDurableRootGroup(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(100, "root", 200)
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []Snapshot{
		{PID: 100, ParentPID: 10, PGID: 200, SessionID: 50, StartToken: "root"},
		{PID: 101, ParentPID: 1, PGID: 200, SessionID: 50, StartToken: "reparented-group-member"},
		{PID: 20, ParentPID: 1, PGID: 50, SessionID: 50, StartToken: "caller"},
	}

	refs, err := discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0] != root || refs[1].PID() != 101 {
		t.Fatalf("root-group refs = %#v, want root and reparented group member", refs)
	}
}

func TestDiscoverOwnedProcessLaunchesTrustsOnlyGroupAndSessionLeaders(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(100, "root", 200)
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []Snapshot{
		{PID: 100, ParentPID: 10, PGID: 200, SessionID: 50, StartToken: "root"},
		{PID: 101, ParentPID: 100, PGID: 101, SessionID: 50, StartToken: "group-leader"},
		{PID: 102, ParentPID: 1, PGID: 101, SessionID: 50, StartToken: "reparented-group-member"},
		{PID: 103, ParentPID: 100, PGID: 103, SessionID: 103, StartToken: "session-leader"},
		{PID: 104, ParentPID: 1, PGID: 104, SessionID: 103, StartToken: "reparented-session-member"},
		{PID: 105, ParentPID: 100, PGID: 900, SessionID: 50, StartToken: "joined-shared-group"},
		{PID: 106, ParentPID: 1, PGID: 900, SessionID: 50, StartToken: "unrelated-shared-group-member"},
	}

	refs, err := discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]struct{}{100: {}, 101: {}, 102: {}, 103: {}, 104: {}, 105: {}}
	if len(refs) != len(want) {
		t.Fatalf("leader-bound refs = %#v, want %d owned processes", refs, len(want))
	}
	for _, ref := range refs {
		if _, exists := want[ref.PID()]; !exists {
			t.Fatalf("unexpected leader-bound ref: pid=%d pgid=%d", ref.PID(), ref.PGID())
		}
		delete(want, ref.PID())
	}
	if len(want) != 0 {
		t.Fatalf("missing leader-bound refs: %#v", want)
	}
}

func TestDiscoverOwnedProcessLaunchesRetainedDescendantDoesNotPromoteSharedGroup(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(100, "root", 100)
	if err != nil {
		t.Fatal(err)
	}
	firstSnapshots := []Snapshot{
		{PID: 100, ParentPID: 10, PGID: 100, SessionID: 100, StartToken: "root"},
		{PID: 101, ParentPID: 100, PGID: 400, SessionID: 50, StartToken: "descendant"},
		{PID: 102, ParentPID: 1, PGID: 400, SessionID: 50, StartToken: "unrelated-peer"},
	}
	first, err := Discover([]launchidentity.LaunchRef{root}, nil, nil, nil, firstSnapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0] != root {
		t.Fatalf("first census refs = %#v, want root and owned descendant", first)
	}
	var retained launchidentity.LaunchRef
	for _, ref := range first {
		if ref.PID() == 101 {
			retained = ref
		}
		if ref.PID() == 102 {
			t.Fatalf("first census claimed shared-group peer: %#v", first)
		}
	}
	if retained.PID() != 101 {
		t.Fatalf("first census omitted retained descendant: %#v", first)
	}

	secondSnapshots := []Snapshot{
		{PID: 100, ParentPID: 10, PGID: 100, SessionID: 100, StartToken: "root"},
		{PID: 101, ParentPID: 1, PGID: 400, SessionID: 50, StartToken: "descendant"},
		{PID: 102, ParentPID: 1, PGID: 400, SessionID: 50, StartToken: "unrelated-peer"},
	}
	second, err := Discover([]launchidentity.LaunchRef{root}, []launchidentity.LaunchRef{retained}, nil, nil, secondSnapshots)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range second {
		if ref.PID() == 102 {
			t.Fatalf("second census promoted retained shared-group peer: %#v", second)
		}
	}
	if len(second) != 2 {
		t.Fatalf("second census refs = %#v, want root and retained descendant", second)
	}
}

func TestDiscoverOwnedProcessLaunchesIgnoresStaleRetainedReference(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(110, "root", 110)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := launchidentity.NewLaunchRef(111, "old-descendant", 400)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := Discover([]launchidentity.LaunchRef{root}, []launchidentity.LaunchRef{stale}, nil, nil, []Snapshot{
		{PID: 110, ParentPID: 10, PGID: 110, SessionID: 110, StartToken: "root"},
		{PID: 111, ParentPID: 1, PGID: 400, SessionID: 50, StartToken: "new-descendant"},
		{PID: 112, ParentPID: 1, PGID: 400, SessionID: 50, StartToken: "unrelated-peer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0] != root {
		t.Fatalf("stale retained refs = %#v, want only root", refs)
	}
}

func TestDiscoverOwnedProcessLaunchesRetainedGroupLeaderDoesNotExtendOwnGroup(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(120, "root", 120)
	if err != nil {
		t.Fatal(err)
	}
	first, err := Discover([]launchidentity.LaunchRef{root}, nil, nil, nil, []Snapshot{
		{PID: 120, ParentPID: 10, PGID: 120, SessionID: 120, StartToken: "root"},
		{PID: 121, ParentPID: 120, PGID: 121, SessionID: 50, StartToken: "group-leader"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var retained launchidentity.LaunchRef
	for _, ref := range first {
		if ref.PID() == 121 {
			retained = ref
		}
	}
	if retained.PID() != 121 {
		t.Fatalf("first census omitted group leader: %#v", first)
	}

	second, err := Discover([]launchidentity.LaunchRef{root}, []launchidentity.LaunchRef{retained}, nil, nil, []Snapshot{
		{PID: 120, ParentPID: 10, PGID: 120, SessionID: 120, StartToken: "root"},
		{PID: 121, ParentPID: 1, PGID: 121, SessionID: 50, StartToken: "group-leader", ScopeMarked: true},
		{PID: 122, ParentPID: 1, PGID: 121, SessionID: 50, StartToken: "group-member"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if containsLaunchRefPID(second, 122) {
		t.Fatalf("retained group leader extended its group: %#v", second)
	}
}

func containsLaunchRefPID(refs []launchidentity.LaunchRef, pid int) bool {
	for _, ref := range refs {
		if ref.PID() == pid {
			return true
		}
	}
	return false
}

func TestDiscoverOwnedProcessLaunchesOwnerlessUsesDurableTopology(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(110, "root", 110)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := Discover(nil, nil, nil, nil, []Snapshot{
		{PID: 110, ParentPID: 1, PGID: 110, SessionID: 110, StartToken: "root"},
		{PID: 111, ParentPID: 110, PGID: 111, SessionID: 110, StartToken: "child"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("ownerless discovery without durable root = %#v, want no roots", refs)
	}
	refs, err = Discover([]launchidentity.LaunchRef{root}, nil, nil, nil, []Snapshot{
		{PID: 110, ParentPID: 1, PGID: 110, SessionID: 110, StartToken: "root"},
		{PID: 111, ParentPID: 110, PGID: 111, SessionID: 110, StartToken: "child"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0] != root || refs[1].PID() != 111 {
		t.Fatalf("ownerless durable topology = %#v, want root and child", refs)
	}
}

func TestDiscoverOwnedProcessLaunchesDoesNotClaimLeaderlessSessionWithoutAnchor(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(300, "exited-root", 300)
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []Snapshot{
		{PID: 301, ParentPID: 1, PGID: 301, SessionID: 300, StartToken: "reparented-child"},
		{PID: 302, ParentPID: 301, PGID: 302, SessionID: 302, StartToken: "nested-session"},
	}

	refs, err := discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0] != root {
		t.Fatalf("discovered refs = %#v, want only historical root", refs)
	}
}

func TestDiscoverOwnedProcessLaunchesMarkedReparentedProcessDoesNotClaimSharedTopology(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(300, "exited-root", 300)
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []Snapshot{
		{PID: 301, ParentPID: 1, PGID: 400, SessionID: 50, StartToken: "marked-reparented", ScopeMarked: true},
		{PID: 302, ParentPID: 301, PGID: 400, SessionID: 50, StartToken: "marked-child"},
		{PID: 303, ParentPID: 1, PGID: 400, SessionID: 50, StartToken: "unrelated-group-peer"},
		{PID: 304, ParentPID: 1, PGID: 500, SessionID: 50, StartToken: "unrelated-session-peer"},
	}

	refs, err := discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 3 {
		t.Fatalf("discovered refs = %#v, want historical root, marked process, and child", refs)
	}
	for _, ref := range refs {
		if ref.PID() == 303 || ref.PID() == 304 {
			t.Fatalf("shared topology peer was claimed: %#v", refs)
		}
	}
}

func TestDiscoverOwnedProcessLaunchesRejectsReusedRootInsideScope(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(400, "original", 400)
	if err != nil {
		t.Fatal(err)
	}
	_, err = discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, []Snapshot{
		{PID: 400, ParentPID: 1, PGID: 400, SessionID: 400, StartToken: "reused"},
	})
	if !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("reused root error = %v, want ErrUnverifiableLaunch", err)
	}
}

func TestDiscoverOwnedProcessLaunchesIgnoresIncompleteUnrelatedSnapshot(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(500, "root", 500)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, []Snapshot{
		{PID: 500, ParentPID: 10, PGID: 500, SessionID: 500, StartToken: "root"},
		{PID: 600, ParentPID: 1, PGID: 600, SessionID: 1, StartToken: "unrelated"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0] != root {
		t.Fatalf("discovered refs = %#v, want only root", refs)
	}
}

func TestDiscoverOwnedProcessLaunchesRejectsIncompleteOwnedSnapshot(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(700, "root", 700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = discoverOwnedProcessLaunches([]launchidentity.LaunchRef{root}, []Snapshot{
		{PID: 700, ParentPID: 10, PGID: 700, SessionID: 700, StartToken: "root"},
		{PID: 701, ParentPID: 700, PGID: 701, SessionID: 1, StartToken: "child"},
	})
	if !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("incomplete owned snapshot error = %v, want ErrUnverifiableLaunch", err)
	}
}

func TestDiscoverOwnedProcessLaunchesUsesOwnerTreeWithoutSignallingInfrastructure(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(300, "exited-root", 300)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := processidentity.NewProcessRef(10, "owner")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := processidentity.NewProcessRef(11, "worker")
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []Snapshot{
		{PID: 10, ParentPID: 1, PGID: 10, SessionID: 10, StartToken: "owner"},
		{PID: 11, ParentPID: 10, PGID: 10, SessionID: 10, StartToken: "worker"},
		{PID: 301, ParentPID: 11, PGID: 301, SessionID: 301, StartToken: "provider-child"},
		{PID: 600, ParentPID: 1, PGID: 600, SessionID: 600, StartToken: "protected-unrelated"},
	}

	refs, err := Discover([]launchidentity.LaunchRef{root}, nil, &owner, []processidentity.ProcessRef{worker}, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0] != root || refs[1].PID() != 301 {
		t.Fatalf("owner-tree refs = %#v, want historical root plus provider child", refs)
	}
}

func TestDiscoverOwnedProcessLaunchesRequiresLiveOwnerWhenBound(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(300, "exited-root", 300)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := processidentity.NewProcessRef(10, "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Discover([]launchidentity.LaunchRef{root}, nil, &owner, nil, []Snapshot{
		{PID: 600, ParentPID: 1, PGID: 600, SessionID: 600, StartToken: "protected-unrelated"},
	})
	if !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("owner-bound discovery without a live owner error = %v, want ErrUnverifiableLaunch", err)
	}
}

func discoverOwnedProcessLaunches(roots []launchidentity.LaunchRef, snapshots []Snapshot) ([]launchidentity.LaunchRef, error) {
	return Discover(roots, nil, nil, nil, snapshots)
}
