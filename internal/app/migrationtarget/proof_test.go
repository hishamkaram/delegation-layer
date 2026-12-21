package migrationtarget_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lockfault"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"
	targetselection "github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/selection"
	generationfixture "github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/testsupport"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// inspectionRootProofBarriers counts the directory barriers of the root
// inspection journal, where a proof of its records is issued, and optionally
// fails them.
type inspectionRootProofBarriers struct {
	faultfixture.BaseFaultInjector
	dir  string
	fail bool
	hits int
}

// The head is already proven under the bootstrap lease. A transient failure
// reading its proposals must abort this call, even if a second read would
// succeed. With no proposals, a clean retry reaches installation selection.
func TestInspectionMigrationRetainsFirstProposalReadFault(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	generationrecord.WriteGroup(t, store, generationfixture.Binding(store.Root, "legacy", true))
	fault := &lockfault.Unlock{
		Path:    filepath.Join(store.Root, "inspection-group", ".operation.lock"),
		Failure: errors.New("injected proposal read unlock failure"),
	}
	lookup := installation.ExecutableLookup{InitialExecutable: filepath.Join(store.Root, "missing", "pueue")}
	prepare := func(injector taskdir.FaultInjector) error {
		return pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
			head, _, err := inspectiongroup.ProveGroupHead(ctx, store)
			if err != nil {
				return err
			}
			previous := store.FaultInjector()
			store.SetFaultInjector(injector)
			defer store.SetFaultInjector(previous)
			_, err = migrationtarget.PrepareInspectionWithLock(ctx, store, head, lookup, pueue.Options{})
			return err
		})
	}
	if err := prepare(fault); !fault.Fired || !errors.Is(err, fault.Failure) {
		t.Fatalf("first proposal read fired=%t, got %v, want the unlock failure", fault.Fired, err)
	}
	if err := prepare(nil); !errors.Is(err, queueprotocol.ErrConfiguration) {
		t.Fatalf("empty proposal retry = %v, want unavailable installation", err)
	}
}

func (b *inspectionRootProofBarriers) OnDirBarrier(path string) error {
	if path != b.dir {
		return nil
	}
	b.hits++
	if b.fail {
		return errors.New("injected inspection head barrier fault")
	}
	return nil
}

// An explicit migration prepares the target this selection returns as a
// recorded migration, so the inspection head and the generation resolved from
// it are both proven first: a failed barrier is uncertain durability and
// selects nothing, and a retry repeats both proofs.
func TestInspectionTargetSelectionProvesTheHeadItSelectsFrom(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	legacy := generationfixture.Binding(store.Root, "legacy", true)
	successor := generationfixture.Binding(store.Root, "successor", true)
	generationrecord.WritePrivate(t, store, successor)
	generationrecord.WriteHistory(t, store, legacy, successor)
	generationrecord.WriteGroup(t, store, legacy)

	selectTarget := func(fail bool) (supervisorref.SupervisorRef, targetselection.Selection, int, error) {
		barriers := &inspectionRootProofBarriers{dir: filepath.Join(store.Root, "inspection-group"), fail: fail}
		previous := store.FaultInjector()
		store.SetFaultInjector(barriers)
		defer store.SetFaultInjector(previous)
		var target supervisorref.SupervisorRef
		var selection targetselection.Selection
		err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
			var selectErr error
			target, selection, selectErr = targetselection.BeforeJournalWithLock(ctx, store, []supervisorref.SupervisorRef{successor})
			return selectErr
		})
		return target, selection, barriers.hits, err
	}

	target, selection, proofs, err := selectTarget(true)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || proofs != 1 {
		t.Fatalf("selection over an unproven head = %v with %d head proofs, want uncertain durability from the one proof", err, proofs)
	}
	if target != (supervisorref.SupervisorRef{}) || selection != targetselection.Undecided {
		t.Fatalf("failed proof selected a target: %+v selection=%v", target, selection)
	}
	target, selection, proofs, err = selectTarget(false)
	if err != nil || target != successor || selection != targetselection.Recorded {
		t.Fatalf("retry selected %+v selection=%v: %v; want the completed private generation", target, selection, err)
	}
	if proofs != 2 {
		t.Fatalf("retry issued %d head proofs, want the head's and the generation's", proofs)
	}
}
