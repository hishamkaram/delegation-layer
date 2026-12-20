package custody_test

import (
	"errors"
	"testing"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// custodyClosureProofFault fails every directory barrier, so no lifetime
// record read after it is armed can be proven durable.
type custodyClosureProofFault struct {
	faultfixture.BaseFaultInjector
	calls int
}

func (f *custodyClosureProofFault) OnDirBarrier(string) error {
	f.calls++
	return errors.New("injected custody closure proof failure")
}

// A released custody owner authorizes removing its inspection only on a
// closure proven durable: a closure whose proof fails is an uncertain error,
// never "nothing pending". Once the proof succeeds the answer returns.
func TestLifetimeCustodyPendingAuthorizesNothingOverAnUnprovenClosure(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	placement := custodyfixture.NewPlacement(t)
	registration := custodyfixture.RecordLifetime(t, td, placement, lifetimerecord.LifetimeTerminationCompleted)
	custodyfixture.BindView(t, registration)
	if err := custody.Release(t.Context(), td, nil); err != nil {
		t.Fatal(err)
	}

	fault := &custodyClosureProofFault{}
	store.SetFaultInjector(fault)
	pending, err := custody.PendingForRemoval(t.Context(), td)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || pending || fault.calls == 0 {
		t.Fatalf("pending over an unproven closure = %t, %v (barriers %d); want an uncertain error", pending, err, fault.calls)
	}

	store.SetFaultInjector(nil)
	if pending, err = custody.PendingForRemoval(t.Context(), td); err != nil || pending {
		t.Fatalf("pending after the proof succeeds = %t, %v; want released", pending, err)
	}
}
