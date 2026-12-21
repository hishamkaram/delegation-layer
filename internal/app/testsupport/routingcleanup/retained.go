package routingcleanup

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchcustody"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Retained struct {
	infrastructurehost.Routing
	store  *taskdir.Store
	source infrabinding.SavedBindingSource
	calls  int
}

func (r *Retained) RecoverSaved(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	if err := ctx.Err(); err != nil {
		return infradisposition.Disposition{}, err
	}
	if _, finite := ctx.Deadline(); !finite {
		return infradisposition.Disposition{}, os.ErrInvalid
	}
	if selected.Root != store.Root || selected.RootID != store.RootID || source.RootID != store.RootID {
		return infradisposition.Disposition{}, infraorigin.ErrIdentity
	}
	r.store, r.source = store, source
	r.calls++
	return infradisposition.Disposition{}, New(store, os.ErrPermission)
}

func (r *Retained) EnsurePrivate(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, error) {
	if err := ctx.Err(); err != nil {
		return infradisposition.Disposition{}, err
	}
	if selected.Root != store.Root || selected.RootID != store.RootID {
		return infradisposition.Disposition{}, infraorigin.ErrIdentity
	}
	r.store = store
	r.calls++
	return infradisposition.Disposition{}, New(store, os.ErrPermission)
}

func (routing *Retained) Close(t *testing.T) {
	t.Helper()
	if routing.store != nil {
		if err := routing.store.Close(); err != nil {
			t.Error(err)
		}
	}
}

func (routing *Retained) RequirePreparation(t *testing.T, dispatchErr error) {
	t.Helper()
	if routing.calls != 1 || routing.store == nil {
		t.Fatalf("real dispatch did not reach independent preparation: calls=%d error=%v", routing.calls, dispatchErr)
	}
}

func (routing *Retained) RequireDispatchCustody(t *testing.T, dispatchErr error) {
	t.Helper()
	var retained *dispatchcustody.Error
	if !errors.Is(dispatchErr, runfailure.ErrTaskCleanupUnresolved) || !errors.As(dispatchErr, &retained) || retained == nil || !retained.Holds(routing.store) {
		t.Fatalf("dispatch lost its actual retained parent or Store: %v", dispatchErr)
	}
	if _, pinErr := routing.store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("dispatch closed its retained Store: %v", pinErr)
	}
}

func (routing *Retained) RequireRoutedStore(t *testing.T, store *taskdir.Store, observationErr error) {
	t.Helper()
	if routing.calls != 1 || routing.store == nil || routing.store == store || routing.source.Kind != infrabinding.SavedBindingTaskSubmission {
		t.Fatalf("real scheduler Status path did not route the committed private source: calls=%d source=%+v error=%v", routing.calls, routing.source, observationErr)
	}
	if _, pinErr := routing.store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("actual Observe closed the routed borrowed Store: %v", pinErr)
	}
}
