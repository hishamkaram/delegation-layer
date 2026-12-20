package schedulercleanup

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchcustody"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/routingcleanup"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestSchedulerCleanupOrdinaryAndSettledViewsRemainNonfatal(t *testing.T) {
	for _, cause := range []error{nil, os.ErrPermission, routingcleanup.New(nil, os.ErrPermission), dispatchcustody.New(os.ErrPermission, nil), &nilSchedulerRetainedStoreError{cause: os.ErrPermission}} {
		result := Classify(cause)
		if errors.Is(result, runfailure.ErrTaskCleanupUnresolved) {
			t.Fatalf("settled or ordinary task error became fatal: %v", result)
		}
		if cause != nil && !errors.Is(result, cause) {
			t.Fatal("ordinary cause was dropped")
		}
	}
}

type nilSchedulerRetainedStoreError struct{ cause error }

func (e *nilSchedulerRetainedStoreError) Error() string               { return "settled test cleanup view" }
func (e *nilSchedulerRetainedStoreError) Unwrap() error               { return e.cause }
func (*nilSchedulerRetainedStoreError) RetainedStore() *taskdir.Store { return nil }
