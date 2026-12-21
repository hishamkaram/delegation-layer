package groupfixture

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// GroupEdgeProofBarriers counts the directory barriers of one journal
// directory and optionally fails them. It observes only the barriers issued
// through the directory hook, which is where a proof of that journal's
// records is issued; barriers a lock open issues for its own file are not
// proofs of records and are not counted.
type GroupEdgeProofBarriers struct {
	faultfixture.BaseFaultInjector
	dir  string
	fail bool
	hits int
}

func NewGroupEdgeProofBarriers(root string, fail bool) *GroupEdgeProofBarriers {
	return &GroupEdgeProofBarriers{dir: filepath.Join(root, "inspection-group"), fail: fail}
}

func (b *GroupEdgeProofBarriers) Hits() int { return b.hits }

func (b *GroupEdgeProofBarriers) OnDirBarrier(path string) error {
	if path != b.dir {
		return nil
	}
	b.hits++
	if b.fail {
		// The cause is a directory that vanished under the barrier. A caller
		// that classified absence by the bare cause would read this failed
		// proof as "no journal" and carry on.
		return fmt.Errorf("injected inspection edge barrier fault: %w", fs.ErrNotExist)
	}
	return nil
}

func WithGroupEdgeProofBarriers(t *testing.T, store *taskdir.Store, fail bool, run func() error) (int, error) {
	t.Helper()
	barriers := NewGroupEdgeProofBarriers(store.Root, fail)
	previous := store.FaultInjector()
	store.SetFaultInjector(barriers)
	defer store.SetFaultInjector(previous)
	err := run()
	return barriers.Hits(), err
}

// PublishVisibleGroupEdge leaves a completed legacy-to-target edge in the root
// journal while the target's own journal has never been created: the state
// after a migration whose publisher stopped right after linking the edge.
func PublishVisibleGroupEdge(ctx context.Context, t *testing.T, f controlfixture.ParentMigrationFixture) (legacy, target grouprecord.GroupRequestRecord) {
	t.Helper()
	legacy, target = supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target)
	if err := inspectiongroup.PrepareGroupMigration(ctx, f.Store, legacy, target); err != nil {
		t.Fatal(err)
	}
	if err := inspectiongroup.CompleteGroupMigration(ctx, f.Store, legacy, target); err != nil {
		t.Fatal(err)
	}
	return legacy, target
}
