package hostoptions_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"

	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestRuntimeRestartAuthorizationBorrowsExactStore(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	calls := 0
	denied := errors.New("fixture root policy denied")
	callback := (hostoptions.Callbacks{RuntimeRestartAuthorization: func(_ context.Context, borrowed *taskdir.Store, from restartstate.RuntimeRestartReference, _ supervisorref.SupervisorRef, _ []queuestatus.Job) error {
		calls++
		if borrowed != store || from != "fixture-reference" {
			t.Error("runtime policy was given another Store or correlation")
		}
		return denied
	}}).RuntimeRestartAuthorizer(store)
	if err := callback(t.Context(), store.Root, "fixture-reference", supervisorref.SupervisorRef{}, nil); !errors.Is(err, denied) || calls != 1 {
		t.Fatalf("borrowed policy lost its exact error/call: calls=%d err=%v", calls, err)
	}
	if err := callback(t.Context(), store.Root+"-foreign", "fixture-reference", supervisorref.SupervisorRef{}, nil); !errors.Is(err, infraorigin.ErrIdentity) || calls != 1 {
		t.Fatalf("foreign root reached borrowed policy: calls=%d err=%v", calls, err)
	}
	if _, err := store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("policy adapter closed its borrowed Store: %v", err)
	}
}
