package ownership

import (
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
)

func DiscoverDarwin(
	roots []launchidentity.LaunchRef,
	retained []launchidentity.LaunchRef,
	_ *processidentity.ProcessRef,
	anchors []processidentity.ProcessRef,
	snapshots []Snapshot,
) ([]launchidentity.LaunchRef, error) {
	// Darwin has no subreaper boundary. The caller is only an observer; using
	// it as an ownership-tree root would claim unrelated children created by
	// the same application. Durable roots, tracked anchors, markers, and their
	// observed topology provide the scope boundary instead.
	return Discover(roots, retained, nil, anchors, snapshots)
}
