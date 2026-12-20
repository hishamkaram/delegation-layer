package dependency_test

import (
	"errors"
	"testing"
	"time"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/prooffault"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A worker result whose completion dependency could not be proven durable is
// uncertain, never a missing or mismatched dependency: a retry repeats the
// proof and reads the same result.
func TestWorkerResultKeepsAFailedDependencyProofUncertain(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := opjournal.OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0)))
	opfixture.Must(t, op.RecordWorkerExitContext(t.Context(), 42, true))
	read := func(fault taskdir.FaultInjector) (bool, error) {
		store.SetFaultInjector(fault)
		defer store.SetFaultInjector(nil)
		result, succeeded, readErr := op.ReadWorkerResultContext(t.Context())
		return result != nil || succeeded, readErr
	}
	counted := &prooffault.Counted{Fail: -1}
	if positive, readErr := read(counted); readErr != nil || !positive {
		t.Fatalf("completed worker result = %t, %v", positive, readErr)
	}
	// The completion is the last dependency the reader proves.
	positive, err := read(&prooffault.Counted{Fail: counted.Seen()})
	if positive || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("worker result over a failed dependency proof = %t, %v; want uncertain durability alone", positive, err)
	}
	if positive, err = read(nil); err != nil || !positive {
		t.Fatalf("worker result after the proof recovered = %t, %v", positive, err)
	}
}
