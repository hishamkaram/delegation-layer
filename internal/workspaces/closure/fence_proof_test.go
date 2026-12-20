package closure

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
)

// refuseFenceProof fails exactly one barrier of an operation journal: the
// first one issued after the lifetime owner lock is opened, which is the
// unlaunched fence transaction's proof.
type refuseFenceProof struct {
	faultfixture.BaseFaultInjector
	journal string
	owned   bool
	failed  bool
}

func (f *refuseFenceProof) OnLockOpen(path string) error {
	if strings.HasSuffix(path, ".lifetime-owner.lock") {
		f.owned = true
	}
	return nil
}

func (f *refuseFenceProof) OnDirBarrier(path string) error {
	if !f.owned || f.failed || path != f.journal {
		return nil
	}
	f.failed = true
	return errors.New("injected fence proof failure")
}

// An expired operation whose native intent exists is refused a fence. When
// the fence transaction cannot prove the intent that refused it, the refusal
// is unproven: OperationClosed returns uncertain durability before recovery,
// which leaves the journal unchanged. A retry whose proofs succeed enters the
// native recovery, which closes the lifetime that never registered a worker.
func TestOperationClosedPropagatesAnUnprovenFenceRefusalBeforeRecovery(t *testing.T) {
	store, operation := operationfixture.NewOperationDeadline(t, time.Now().Add(time.Second))
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	facts := lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "pg:" + operation.Request().OperationID, BootID: boot, Deadline: operation.Deadline()}
	_, err = operation.RecordLifetimeIntentContext(t.Context(), facts)
	if err = errors.Join(err, owner.Release()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(operation.Deadline()) + 10*time.Millisecond)
	journal := operationfiles.OperationDirectory(store, operation.Request().OperationID)
	before := journalNames(t, journal)

	fault := &refuseFenceProof{journal: journal}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	proof, err := OperationClosed(t.Context(), operation)
	if !fault.failed || !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.ValueOf(proof).IsZero() {
		t.Fatalf("closure with an unproven fence refusal = %+v, %v (fence proof failed: %t); want uncertain durability and no proof", proof, err, fault.failed)
	}
	if after := journalNames(t, journal); !slices.Equal(before, after) {
		t.Fatalf("journal after an unproven fence refusal = %v; want unchanged %v", after, before)
	}

	proof, err = OperationClosed(t.Context(), operation)
	if err != nil || proof.Kind() != lifetimeclosure.LifetimeClosureUnregisteredRecovered {
		t.Fatalf("closure retry with proofs available = %+v, %v; want the native recovery to close the unregistered lifetime", proof, err)
	}
}

func journalNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}
