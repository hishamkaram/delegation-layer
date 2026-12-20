package observedproof_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestObservedWorkerProofRequiresBoundCompletion(t *testing.T) {
	for _, succeeded := range []bool{true, false} {
		state := "failed"
		if succeeded {
			state = "succeeded"
		}
		for _, name := range []string{recordname.Result, recordname.Completion, recordname.Start} {
			t.Run(state+"/"+name, func(t *testing.T) {
				store, request, binding := opfixture.New(t)
				op, err := opjournal.OpenOperation(store, request, binding, time.Unix(100, 0))
				opfixture.Must(t, err)
				t.Cleanup(func() { opfixture.Must(t, op.Close()) })
				permit, err := op.ClaimStart(time.Unix(101, 0))
				opfixture.Must(t, err)
				opfixture.Must(t, permit.Consume())
				opfixture.Must(t, op.RecordReceipt(42))
				opfixture.Must(t, op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0)))
				opfixture.Must(t, op.RecordWorkerExitContext(t.Context(), 42, succeeded))
				result, observedSuccess, err := op.ReadWorkerResultContext(t.Context())
				opfixture.Must(t, err)
				if result == nil || observedSuccess != succeeded {
					t.Fatalf("invalid completed fixture: result=%+v succeeded=%t", result, observedSuccess)
				}
				opfixture.Must(t, os.Remove(filepath.Join(store.Root, "inspections", op.Request().TaskID, name)))
				result, observedSuccess, err = op.ReadWorkerResultContext(t.Context())
				if result != nil || observedSuccess || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, taskfault.ErrIdentityMismatch) || task.RecordAbsent(err) {
					t.Fatalf("missing observed %s: result=%+v succeeded=%t error=%v", name, result, observedSuccess, err)
				}
			})
		}
	}
}
