package ownership

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/launchset"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func Discover(
	roots []launchidentity.LaunchRef,
	retained []launchidentity.LaunchRef,
	owner *processidentity.ProcessRef,
	anchors []processidentity.ProcessRef,
	snapshots []Snapshot,
) ([]launchidentity.LaunchRef, error) {
	byPID, err := indexProcessScopeSnapshots(snapshots)
	if err != nil {
		return nil, err
	}
	infrastructure := Infrastructure(owner, anchors)
	owned, err := seedProcessOwnershipWithRetained(roots, retained, snapshots, byPID, infrastructure)
	if err != nil {
		return nil, err
	}
	ownerLive, err := seedOwnerProcessTree(owner, anchors, snapshots, byPID, owned)
	if err != nil {
		return nil, err
	}
	if owner != nil && !ownerLive {
		return nil, fmt.Errorf("%w: process-scope owner is absent or has changed identity", scopeerr.ErrUnverifiableLaunch)
	}
	if err = expandProcessOwnershipExcluding(owned, snapshots, infrastructure); err != nil {
		return nil, err
	}
	return ownedProcessLaunchRefs(roots, snapshots, owned, infrastructure)
}

func Infrastructure(owner *processidentity.ProcessRef, anchors []processidentity.ProcessRef) []processidentity.ProcessRef {
	result := make([]processidentity.ProcessRef, 0, len(anchors)+1)
	if owner != nil {
		result = append(result, *owner)
	}
	for _, anchor := range anchors {
		if !containsProcessRef(result, anchor) {
			result = append(result, anchor)
		}
	}
	return result
}

func containsProcessRef(refs []processidentity.ProcessRef, candidate processidentity.ProcessRef) bool {
	for _, ref := range refs {
		if ref.PID() == candidate.PID() && incarnation.Matches(ref.StartToken(), candidate.StartToken()) {
			return true
		}
	}
	return false
}

func IsInfrastructure(snapshot Snapshot, refs []processidentity.ProcessRef) bool {
	for _, ref := range refs {
		if snapshot.PID == ref.PID() && incarnation.Matches(snapshot.StartToken, ref.StartToken()) {
			return true
		}
	}
	return false
}

func seedOwnerProcessTree(
	owner *processidentity.ProcessRef,
	anchors []processidentity.ProcessRef,
	snapshots []Snapshot,
	byPID map[int]Snapshot,
	owned *processOwnershipClosure,
) (bool, error) {
	infrastructure := Infrastructure(owner, anchors)
	if len(infrastructure) == 0 {
		return false, nil
	}
	liveInfrastructure, err := liveInfrastructureProcesses(infrastructure, byPID)
	if err != nil {
		return false, err
	}
	ownerLive := processRefIsLive(owner, liveInfrastructure)
	if len(liveInfrastructure) == 0 {
		return ownerLive, nil
	}
	tree := descendantProcessTree(snapshots, liveInfrastructure)
	if err := addOwnedProcessTree(snapshots, tree, liveInfrastructure, owned); err != nil {
		return false, err
	}
	return ownerLive, nil
}

func liveInfrastructureProcesses(infrastructure []processidentity.ProcessRef, byPID map[int]Snapshot) (map[int]Snapshot, error) {
	live := make(map[int]Snapshot, len(infrastructure))
	for _, ref := range infrastructure {
		if err := incarnation.Validate(ref.PID(), ref.StartToken()); err != nil {
			return nil, err
		}
		current, exists := byPID[ref.PID()]
		if !exists || !incarnation.Matches(current.StartToken, ref.StartToken()) {
			continue
		}
		live[current.PID] = current
	}
	return live, nil
}

func processRefIsLive(ref *processidentity.ProcessRef, live map[int]Snapshot) bool {
	if ref == nil {
		return false
	}
	current, exists := live[ref.PID()]
	return exists && incarnation.Matches(current.StartToken, ref.StartToken())
}

func descendantProcessTree(snapshots []Snapshot, roots map[int]Snapshot) map[int]struct{} {
	tree := make(map[int]struct{}, len(roots))
	for pid := range roots {
		tree[pid] = struct{}{}
	}
	for changed := true; changed; {
		changed = false
		for _, snapshot := range snapshots {
			if _, exists := tree[snapshot.PID]; exists {
				continue
			}
			if _, parentOwned := tree[snapshot.ParentPID]; !parentOwned {
				continue
			}
			tree[snapshot.PID] = struct{}{}
			changed = true
		}
	}
	return tree
}

func addOwnedProcessTree(
	snapshots []Snapshot,
	tree map[int]struct{},
	infrastructure map[int]Snapshot,
	owned *processOwnershipClosure,
) error {
	for _, snapshot := range snapshots {
		if _, inTree := tree[snapshot.PID]; !inTree {
			continue
		}
		if current, infrastructureProcess := infrastructure[snapshot.PID]; infrastructureProcess && incarnation.Matches(current.StartToken, snapshot.StartToken) {
			continue
		}
		if err := validateOwnedProcessSnapshot(snapshot); err != nil {
			return err
		}
		owned.add(snapshot)
	}
	return nil
}

type processOwnershipClosure struct {
	pids     map[int]struct{}
	groups   map[int]struct{}
	sessions map[int]struct{}
}

func newProcessOwnershipClosure() *processOwnershipClosure {
	return &processOwnershipClosure{
		pids:     make(map[int]struct{}),
		groups:   make(map[int]struct{}),
		sessions: make(map[int]struct{}),
	}
}

func (o *processOwnershipClosure) add(snapshot Snapshot) {
	o.pids[snapshot.PID] = struct{}{}
	if snapshot.PGID == snapshot.PID {
		o.groups[snapshot.PGID] = struct{}{}
	}
	if snapshot.SessionID == snapshot.PID {
		o.sessions[snapshot.SessionID] = struct{}{}
	}
}

func (o *processOwnershipClosure) addExact(snapshot Snapshot) {
	o.pids[snapshot.PID] = struct{}{}
}

func (o *processOwnershipClosure) addRoot(snapshot Snapshot) {
	o.add(snapshot)
	// A durable launch reference binds its current process group to this
	// scope. Other observed processes may extend ownership only when they lead
	// a new group or session; inheriting a shared login session is not proof.
	o.groups[snapshot.PGID] = struct{}{}
}

func (o *processOwnershipClosure) containsPID(pid int) bool {
	_, exists := o.pids[pid]
	return exists
}

func (o *processOwnershipClosure) relates(snapshot Snapshot) bool {
	_, parentOwned := o.pids[snapshot.ParentPID]
	_, groupOwned := o.groups[snapshot.PGID]
	_, sessionOwned := o.sessions[snapshot.SessionID]
	return parentOwned || groupOwned || sessionOwned
}

func indexProcessScopeSnapshots(snapshots []Snapshot) (map[int]Snapshot, error) {
	byPID := make(map[int]Snapshot, len(snapshots))
	for _, snapshot := range snapshots {
		if snapshot.PID <= 1 || snapshot.ParentPID < 0 {
			return nil, fmt.Errorf(
				"%w: invalid process-scope topology PID=%d PPID=%d",
				scopeerr.ErrUnverifiableLaunch,
				snapshot.PID,
				snapshot.ParentPID,
			)
		}
		if _, exists := byPID[snapshot.PID]; exists {
			return nil, fmt.Errorf("%w: duplicate process-scope PID %d", scopeerr.ErrUnverifiableLaunch, snapshot.PID)
		}
		byPID[snapshot.PID] = snapshot
	}
	return byPID, nil
}

func seedProcessOwnershipWithRetained(
	roots []launchidentity.LaunchRef,
	retained []launchidentity.LaunchRef,
	snapshots []Snapshot,
	byPID map[int]Snapshot,
	excluded []processidentity.ProcessRef,
) (*processOwnershipClosure, error) {
	owned := newProcessOwnershipClosure()
	if err := seedProcessOwnershipRoots(owned, roots, byPID); err != nil {
		return nil, err
	}
	if err := seedRetainedProcessOwnership(owned, retained, byPID, excluded); err != nil {
		return nil, err
	}
	if err := seedMarkedProcessOwnership(owned, snapshots, excluded); err != nil {
		return nil, err
	}
	return owned, nil
}

func seedProcessOwnershipRoots(owned *processOwnershipClosure, roots []launchidentity.LaunchRef, byPID map[int]Snapshot) error {
	for _, root := range roots {
		if err := launchidentity.Validate(root); err != nil || root.PGID() <= 1 {
			return fmt.Errorf("%w: invalid process-scope root", scopeerr.ErrInvalidLaunchRef)
		}
		current, exists := byPID[root.PID()]
		if !exists {
			continue
		}
		verified, err := verifyProcessScopeRoot(root, current)
		if err != nil {
			return err
		}
		if verified {
			owned.addRoot(current)
		}
	}
	return nil
}

func seedRetainedProcessOwnership(owned *processOwnershipClosure, retained []launchidentity.LaunchRef, byPID map[int]Snapshot, excluded []processidentity.ProcessRef) error {
	for _, ref := range retained {
		if err := launchidentity.Validate(ref); err != nil || ref.PGID() <= 1 {
			return fmt.Errorf("%w: invalid retained process-scope reference", scopeerr.ErrInvalidLaunchRef)
		}
		current, exists := byPID[ref.PID()]
		if !exists || !incarnation.Matches(current.StartToken, ref.StartToken()) || IsInfrastructure(current, excluded) {
			continue
		}
		if err := validateOwnedProcessSnapshot(current); err != nil {
			return err
		}
		// A retained reference proves only this exact process. It cannot grant
		// ownership to peers that happen to share its group or session.
		owned.addExact(current)
	}
	return nil
}

func seedMarkedProcessOwnership(owned *processOwnershipClosure, snapshots []Snapshot, excluded []processidentity.ProcessRef) error {
	for _, snapshot := range snapshots {
		if !snapshot.ScopeMarked || owned.containsPID(snapshot.PID) || IsInfrastructure(snapshot, excluded) {
			continue
		}
		if err := validateOwnedProcessSnapshot(snapshot); err != nil {
			return err
		}
		owned.add(snapshot)
	}
	return nil
}

func verifyProcessScopeRoot(root launchidentity.LaunchRef, current Snapshot) (bool, error) {
	if current.StartToken == "" {
		return false, fmt.Errorf("%w: PID %d has no stable start identity", scopeerr.ErrUnverifiableLaunch, root.PID())
	}
	if !incarnation.Matches(current.StartToken, root.StartToken()) {
		if current.PGID == root.PGID() || current.SessionID == root.PGID() {
			return false, fmt.Errorf("%w: PID %d was reused inside recorded process scope %d", scopeerr.ErrUnverifiableLaunch, root.PID(), root.PGID())
		}
		return false, nil
	}
	if err := validateOwnedProcessSnapshot(current); err != nil {
		return false, err
	}
	if current.PGID != root.PGID() && current.SessionID != root.PGID() {
		return false, fmt.Errorf("%w: recorded launch PID %d left process scope %d", scopeerr.ErrUnverifiableLaunch, root.PID(), root.PGID())
	}
	return true, nil
}

func expandProcessOwnershipExcluding(owned *processOwnershipClosure, snapshots []Snapshot, excluded []processidentity.ProcessRef) error {
	for changed := true; changed; {
		changed = false
		for _, snapshot := range snapshots {
			if owned.containsPID(snapshot.PID) || IsInfrastructure(snapshot, excluded) || !owned.relates(snapshot) {
				continue
			}
			if err := validateOwnedProcessSnapshot(snapshot); err != nil {
				return err
			}
			owned.add(snapshot)
			changed = true
		}
	}
	return nil
}

func ownedProcessLaunchRefs(
	roots []launchidentity.LaunchRef,
	snapshots []Snapshot,
	owned *processOwnershipClosure,
	excluded []processidentity.ProcessRef,
) ([]launchidentity.LaunchRef, error) {
	result := make([]launchidentity.LaunchRef, 0, len(roots)+len(owned.pids))
	for _, root := range roots {
		result = launchset.AppendUnique(result, root)
	}
	for _, snapshot := range snapshots {
		if !owned.containsPID(snapshot.PID) || snapshot.Zombie || IsInfrastructure(snapshot, excluded) {
			continue
		}
		ref, err := launchidentity.NewLaunchRef(snapshot.PID, snapshot.StartToken, snapshot.PGID)
		if err != nil {
			return nil, err
		}
		result = launchset.AppendUnique(result, ref)
	}
	return result, nil
}
